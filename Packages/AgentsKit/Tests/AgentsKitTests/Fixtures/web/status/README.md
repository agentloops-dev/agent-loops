# status/

`rows.json`: the shape, symbol, colour and words of an agent's row in the Mac's sessions list:
`StatusShape(row:isComingBack:)`, `StatusShape.isTinted` and `StatusShape.words(row:isComingBack:)`
(`UI/StatusShape.swift`), which `StatusIcon` in `App/Sources/AgentList/AgentRow.swift` draws.

`agreement.json` (#8228): every combination of what `StatusShape.init(state:…)` (the card) and
`AgentGroup.init(for:…)` (the sidebar) read (state, report, outcome asked, event wait, ending,
allowance, coming back), with the shape, the group and `SidebarSmartRow.home` (not pinned) that
Swift gives. One row a line; `columns` names the cells, `parts` holds the Swift-encoded agent and
the values the rows put on it. `why` is null where the shape and the group agree (`agree`), else a
key of `byDesign` or of `knownBugs` (the issue that tracks it). Written by `StatusAgreementTests`;
`Web/test/statusAgreement.test.mjs` runs the web's `shapeOf`, `groupOf` and `home` over it, and the
TLA+ model of the session lifecycle (#8229) reads it.
