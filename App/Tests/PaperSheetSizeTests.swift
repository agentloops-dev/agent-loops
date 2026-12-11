import Testing
@testable import Agents

/// The sheet on iPhone and iPad (#9234; `docs/reference/design-system.md`, "Sheets and
/// Settings"): medium for one question, large for a form or settings, and on iPad a form sheet
/// at 520 or 640. The primary says Try Again after a failure (#8755). The rules are shared, so
/// the Mac's tests hold them for the Remote too.
@Suite("Paper sheet sizes and primary")
struct PaperSheetSizeTests {
    @Test("Only one question opens at the medium detent")
    func detents() {
        #expect(PaperSheetSize.question.opensAtMedium)
        #expect(!PaperSheetSize.form.opensAtMedium)
        #expect(!PaperSheetSize.wide.opensAtMedium)
    }

    @Test("iPad form sheets are 520, or 640 for a list or a long form")
    func formWidths() {
        #expect(PaperSheetSize.question.formWidth == 520)
        #expect(PaperSheetSize.form.formWidth == 520)
        #expect(PaperSheetSize.wide.formWidth == 640)
        #expect(PaperSheetSize.form.formWidth == Paper.SheetWidth.regular)
        #expect(PaperSheetSize.wide.formWidth == Paper.SheetWidth.wide)
    }

    @Test("The primary says its own words, and Try Again after a failure")
    @MainActor
    func primaryWords() {
        let primary = PaperSheetPrimary(title: "Create machine", busyVerb: "Creating…") {}
        #expect(primary.title(failed: false) == "Create machine")
        #expect(primary.title(failed: true) == "Try Again")
        #expect(primary.isEnabled)
    }
}
