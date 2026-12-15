#if os(iOS)
import SwiftUI

/// A single row of composer pills. Fade the trailing edge while more pills are off screen.
struct PromptPillRow<Content: View>: View {
    @ViewBuilder var content: Content
    @State private var hasMore = false

    var body: some View {
        ScrollView(.horizontal) {
            HStack(spacing: Paper.Space.xs) {
                content
            }
        }
        .scrollIndicators(.hidden)
        .scrollBounceBehavior(.basedOnSize)
        .onScrollGeometryChange(for: Bool.self) { geometry in
            geometry.visibleRect.maxX < geometry.contentSize.width - 1
        } action: { _, more in
            hasMore = more
        }
        .mask {
            HStack(spacing: 0) {
                Rectangle()
                if hasMore {
                    LinearGradient(colors: [.black, .clear], // design-token-ignore gradient: Mask alpha fades the scroll edge.
                                   startPoint: .leading, endPoint: .trailing)
                        .frame(width: Paper.Space.l)
                }
            }
        }
    }
}
#endif
