import AgentsKitCore
import AuthenticationServices
import Security
import SwiftUI

/// A button for each sign-in provider the control plane turned on (#995), each running its
/// provider's own sign-in on this device and handing back what it gave: Apple's native sheet,
/// Google in an authentication session with PKCE, GitHub by the device flow. The nonce is the
/// one this client made for the connection; the token goes only to the control plane, which
/// checks it and forgets it. The same on the Mac and the Remote.
struct SignInButtons: View {
    /// The providers on.
    let providers: DaemonAPI.SignInProviders
    let nonce: String
    /// What the sign-in gave, once signed in.
    let answered: (ControlSignIn.Answer) -> Void
    /// Why a sign-in did not finish; nothing for a cancelled one.
    let failed: (String) -> Void

    @Environment(\.webAuthenticationSession) private var webAuthenticationSession
    @Environment(\.openURL) private var openURL
    @Environment(\.colorScheme) private var colorScheme
    @State private var busy: String?
    @State private var device: GitHubDeviceFlow.DeviceCode?
    @State private var github: Task<Void, Never>?

    var body: some View {
        VStack(alignment: .leading, spacing: 10) {
            ForEach(providers.turnedOn) { row in
                switch row.provider {
                case "apple" where !AppleSignIn.available:
                    Text(SignInWords.appleNotInThisApp)
                        .appText(.supporting)
                        .foregroundStyle(.secondary)
                        .fixedSize(horizontal: false, vertical: true)
                case "apple":
                    SignInWithAppleButton(.signIn) { request in
                        request.nonce = nonce
                        request.requestedScopes = [.fullName, .email]
                    } onCompletion: { result in
                        apple(result)
                    }
                    .signInWithAppleButtonStyle(colorScheme == .dark ? .white : .black)
                    .frame(height: 36)
                    .disabled(busy != nil)
                case "google":
                    Button { Task { await google(row) } } label: {
                        Label(SignInWords.button("google"), icon: "g.circle").frame(maxWidth: .infinity)
                    }
                    .buttonStyle(.paper)
                    .controlSize(.large)
                    .disabled(busy != nil || row.clientID == nil)
                case "github":
                    Button { startGitHub(row) } label: {
                        Label(SignInWords.button("github"), icon: "chevron.left.forwardslash.chevron.right")
                            .frame(maxWidth: .infinity)
                    }
                    .buttonStyle(.paper)
                    .controlSize(.large)
                    .disabled(busy != nil || row.clientID == nil)
                default:
                    EmptyView()
                }
            }
            if let device {
                deviceCode(device)
            } else if busy != nil {
                ProgressView().controlSize(.small)
            }
        }
        .onDisappear { github?.cancel() }
    }

    private func deviceCode(_ code: GitHubDeviceFlow.DeviceCode) -> some View {
        VStack(alignment: .leading, spacing: 6) {
            Text("Your code").appText(.fine).foregroundStyle(.secondary)
            Text(code.userCode).appText(.title).monospaced().textSelection(.enabled)
            Text("Type it on github.com, then come back here.").appText(.supporting).foregroundStyle(.secondary)
            // One above another on iOS, so none is cut off at large text sizes (#2081).
            codeActions {
                Button("Copy Code") { Clipboard.copy(code.userCode) }
                Button("Open github.com Again") { openURL(code.verificationURI) }
                Button("Cancel", role: .cancel) {
                    github?.cancel()
                    self.device = nil
                    busy = nil
                }
            }
            // In a Form row, as Sign In… on the Remote has it: Copy Code must not cancel too.
            .rowButtons()
        }
    }

    @ViewBuilder
    private func codeActions(@ViewBuilder _ buttons: () -> some View) -> some View {
        #if os(iOS)
        VStack(alignment: .leading, spacing: 10) { buttons() }
        #else
        HStack { buttons() }.controlSize(.small)
        #endif
    }

    private func apple(_ result: Result<ASAuthorization, any Error>) {
        switch result {
        case .success(let authorization):
            guard let credential = authorization.credential as? ASAuthorizationAppleIDCredential,
                  let data = credential.identityToken, let token = String(data: data, encoding: .utf8) else {
                failed("Apple gave no sign-in. Try again.")
                return
            }
            answered(.token(provider: "apple", token: token))
        case .failure(let error):
            if (error as? ASAuthorizationError)?.code == .canceled { return }
            failed(error.localizedDescription)
        }
    }

    private func google(_ row: DaemonAPI.SignInProvider) async {
        guard let clientID = row.clientID else { return }
        busy = "google"
        defer { busy = nil }
        let flow = GoogleSignInFlow(clientID: clientID, nonce: nonce)
        do {
            let callback = try await webAuthenticationSession.authenticate(
                using: flow.authorizeURL, callback: .customScheme(flow.callbackScheme),
                preferredBrowserSession: .ephemeral, additionalHeaderFields: [:])
            let token = try await flow.idToken(code: flow.code(from: callback))
            answered(.token(provider: "google", token: token))
        } catch let error as ASWebAuthenticationSessionError where error.code == .canceledLogin {
            return
        } catch let error as IdentityProviders.Failure {
            failed(error.description)
        } catch {
            failed(error.localizedDescription)
        }
    }

    private func startGitHub(_ row: DaemonAPI.SignInProvider) {
        guard let clientID = row.clientID else { return }
        busy = "github"
        github = Task {
            defer {
                busy = nil
                device = nil
            }
            do {
                let token = try await GitHubDeviceFlow(clientID: clientID).run { code in
                    await MainActor.run {
                        device = code
                        Clipboard.copy(code.userCode)
                        openURL(code.verificationURI)
                    }
                }
                answered(.token(provider: "github", token: token))
            } catch is CancellationError {
                return
            } catch let error as IdentityProviders.Failure {
                failed(error.description)
            } catch {
                if !Task.isCancelled { failed(error.localizedDescription) }
            }
        }
    }
}

/// Whether this app can open Apple's native sign-in sheet (#4279). The sheet needs the
/// `com.apple.developer.applesignin` entitlement: the Remote has it; the one Mac app (#4224)
/// has not, and the sheet fails there with AuthorizationError 1000.
enum AppleSignIn {
    static let available: Bool = {
        #if os(macOS)
        guard let task = SecTaskCreateFromSelf(nil) else { return false }
        return SecTaskCopyValueForEntitlement(task, "com.apple.developer.applesignin" as CFString, nil) != nil
        #else
        return true
        #endif
    }()
}

/// The clipboard on the Mac and the Remote.
enum Clipboard {
    static func copy(_ text: String) {
        #if os(macOS)
        NSPasteboard.general.clearContents()
        NSPasteboard.general.setString(text, forType: .string)
        #else
        UIPasteboard.general.string = text
        #endif
    }
}
