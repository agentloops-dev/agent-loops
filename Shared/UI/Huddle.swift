import SwiftUI

/// The mark over the empty page of a new session (#987, #1007, #10056): the approved Dragon
/// Rider logo, which replaced the three Blobs. Decorative: it says nothing VoiceOver needs,
/// as the Blobs did, and it is still, so a window that is not active or one with Reduce
/// Motion has nothing to rest (#8883).
struct Huddle: View {
    var height: CGFloat = 72

    var body: some View {
        Image(decorative: "DragonRiderMark")
            .resizable()
            .scaledToFit()
            .frame(width: height, height: height)
            .accessibilityHidden(true)
    }
}
