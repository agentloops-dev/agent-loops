import SwiftUI

/// The prompt box's own layout (#10126, preview #10125 version 2). Its three subviews, in
/// order: Attach, the field, the trailing actions (Dictate, Voice mode and the one of Send,
/// Stop or Queue). One visible line: all three on one row. Two or more visible lines (a
/// line break, or words that wrap): the field on top, then a row with Attach on the left and
/// the actions on the right.
///
/// The lines are counted here, in layout, at the width the field has in the one-line row: no
/// state, no measured width kept in a view, no animation (#5189, #5947). The choice is a pure
/// function of the words and the width offered, so it cannot go back and forth. Hysteresis:
/// once stacked, the box goes back to one row only when the words fit that row with `slack`
/// to spare, so a word on the edge does not flip it at each letter.
///
/// The field keeps its place in the tree in both layouts, so focus and the cursor stay.
struct PromptComposerLayout: Layout {
    /// A line break in the words: always two or more lines.
    var hasLineBreak: Bool
    var spacing: CGFloat = Paper.Space.s
    /// Space between the field and the row of actions under it.
    var rowSpacing: CGFloat = Paper.Space.s
    /// How much room the words must leave in the one-line row to go back to it.
    var slack: CGFloat = Paper.Space.l

    struct Cache {
        var stacked = false
    }

    func makeCache(subviews: Subviews) -> Cache { Cache() }
    /// Kept across updates, for the hysteresis.
    func updateCache(_ cache: inout Cache, subviews: Subviews) {}

    func sizeThatFits(proposal: ProposedViewSize, subviews: Subviews, cache: inout Cache) -> CGSize {
        guard subviews.count == 3 else { return .zero }
        let width = proposal.width.flatMap { $0.isFinite ? $0 : nil } ?? ideal(subviews).width
        let stacked = stacked(width: width, subviews: subviews, cache: &cache, keep: false)
        let (attach, field, actions) = (subviews[0], subviews[1], subviews[2])
        let attachSize = attach.sizeThatFits(.unspecified)
        let actionsSize = actions.sizeThatFits(.unspecified)
        if stacked {
            let fieldSize = field.sizeThatFits(.init(width: width, height: nil))
            let row = max(attachSize.height, actionsSize.height)
            return CGSize(width: width, height: fieldSize.height + rowSpacing + row)
        }
        let fieldSize = field.sizeThatFits(.init(width: inlineWidth(width, attachSize, actionsSize), height: nil))
        return CGSize(width: width, height: max(attachSize.height, fieldSize.height, actionsSize.height))
    }

    func placeSubviews(in bounds: CGRect, proposal: ProposedViewSize, subviews: Subviews, cache: inout Cache) {
        guard subviews.count == 3 else { return }
        let stacked = stacked(width: bounds.width, subviews: subviews, cache: &cache, keep: true)
        let (attach, field, actions) = (subviews[0], subviews[1], subviews[2])
        let attachSize = attach.sizeThatFits(.unspecified)
        let actionsSize = actions.sizeThatFits(.unspecified)
        if stacked {
            let fieldSize = field.sizeThatFits(.init(width: bounds.width, height: nil))
            field.place(at: bounds.origin, proposal: .init(width: bounds.width, height: fieldSize.height))
            let row = max(attachSize.height, actionsSize.height)
            let rowMidY = bounds.minY + fieldSize.height + rowSpacing + row / 2
            attach.place(at: CGPoint(x: bounds.minX, y: rowMidY), anchor: .leading, proposal: .unspecified)
            actions.place(at: CGPoint(x: bounds.maxX, y: rowMidY), anchor: .trailing, proposal: .unspecified)
            return
        }
        let fieldWidth = inlineWidth(bounds.width, attachSize, actionsSize)
        let fieldSize = field.sizeThatFits(.init(width: fieldWidth, height: nil))
        attach.place(at: CGPoint(x: bounds.minX, y: bounds.midY), anchor: .leading, proposal: .unspecified)
        field.place(at: CGPoint(x: bounds.minX + attachSize.width + spacing, y: bounds.midY), anchor: .leading,
                    proposal: .init(width: fieldWidth, height: fieldSize.height))
        actions.place(at: CGPoint(x: bounds.maxX, y: bounds.midY), anchor: .trailing, proposal: .unspecified)
    }

    /// The field's width in the one-line row.
    private func inlineWidth(_ width: CGFloat, _ attach: CGSize, _ actions: CGSize) -> CGFloat {
        max(0, width - attach.width - actions.width - spacing * 2)
    }

    private func ideal(_ subviews: Subviews) -> CGSize {
        let attach = subviews[0].sizeThatFits(.unspecified)
        let field = subviews[1].sizeThatFits(.unspecified)
        let actions = subviews[2].sizeThatFits(.unspecified)
        return CGSize(width: attach.width + field.width + actions.width + spacing * 2,
                      height: max(attach.height, field.height, actions.height))
    }

    /// Whether the words take two or more lines in the one-line row's field. `sizeThatFits`
    /// only reads the last answer; `placeSubviews`, at the width really given, keeps it. So
    /// a probe at another width never moves it, and the two passes at one width agree.
    private func stacked(width: CGFloat, subviews: Subviews, cache: inout Cache, keep: Bool) -> Bool {
        let attach = subviews[0].sizeThatFits(.unspecified)
        let actions = subviews[2].sizeThatFits(.unspecified)
        let fieldWidth = max(0, inlineWidth(width, attach, actions) - (cache.stacked ? slack : 0))
        let oneLine = subviews[1].sizeThatFits(.init(width: .infinity, height: nil)).height
        let atWidth = subviews[1].sizeThatFits(.init(width: fieldWidth, height: nil)).height
        let stacked = hasLineBreak || atWidth > oneLine + 1
        if keep { cache.stacked = stacked }
        return stacked
    }
}
