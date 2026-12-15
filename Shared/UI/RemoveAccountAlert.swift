import AgentsKitCore
import SwiftUI

extension View {
    /// "Remove <account>?", a held alert on the Mac and the Remote (#9236): what it stops and
    /// where its sign-in is deleted from, Remove and Cancel. Closing it sets `removing` to nil.
    func removeAccountAlert(_ removing: Binding<AccountProfile?>, stopping: @escaping (AccountProfile) -> Int,
                            from place: String, remove: @escaping (AccountProfile) -> Void) -> some View {
        heldAlert("Remove \(removing.wrappedValue?.name ?? "this account")?",
                  isPresented: Binding(get: { removing.wrappedValue != nil },
                                       set: { if !$0 { removing.wrappedValue = nil } }),
                  presenting: removing.wrappedValue) { account in
            Button("Remove", role: .destructive) { remove(account) }
            Button("Cancel", role: .cancel) {}
        } message: { account in
            Text(AccountWords.removeMessage(stopping: stopping(account), from: place))
        }
    }
}
