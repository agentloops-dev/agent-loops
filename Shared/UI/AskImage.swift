import AgentsKitCore
import SwiftUI

/// The screenshot an agent attached to its question (#9653), drawn above the question's
/// answers on its card, on the Mac and the Remote. The page draws the same in Cards.tsx.
///
/// It is read as the asking agent, through the chat's `picture` action, so the files rules
/// apply and the image stays on the customer's systems. When it cannot be read, the card
/// says so in a line and stays answerable.
struct AskImage: View {
    let path: String
    @Environment(\.chatActions) private var actions
    @State private var shown = Shown.loading

    private enum Shown {
        case loading, picture(Image), gone
    }

    static let maxHeight: CGFloat = 240

    var body: some View {
        Group {
            switch shown {
            case .loading:
                ProgressView().controlSize(.small)
            case .picture(let image):
                image.resizable().scaledToFit()
                    .frame(maxHeight: Self.maxHeight)
                    .clipShape(RoundedRectangle(cornerRadius: Paper.Radius.control))
                    .accessibilityLabel("Screenshot \(URL(filePath: path).lastPathComponent)")
            case .gone:
                Text("The screenshot is not available now.").appText(.fine).foregroundStyle(Paper.secondary)
            }
        }
        .frame(maxWidth: .infinity, alignment: .leading)
        .task(id: path) {
            if let image = await actions.picture(ShownFile(path: path)) {
                shown = .picture(image)
            } else {
                shown = .gone
            }
        }
    }
}
