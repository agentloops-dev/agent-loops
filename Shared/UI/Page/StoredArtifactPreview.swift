import AgentsKitCore
import PDFKit
import SwiftUI
import UniformTypeIdentifiers

/// A read-only file from an immutable artifact version. Use the document and image
/// views for their formats, and the system PDF view for PDF navigation and selection.
struct StoredArtifactPreview: View {
    let layer: DaemonAPI.StoredArtifactLayer

    #if os(macOS)
    @State private var zoom = ImageZoom()
    #endif

    var body: some View {
        Group {
            if let data = layer.data {
                preview(data)
            } else {
                unavailable
            }
        }
        .frame(maxWidth: .infinity, maxHeight: .infinity)
        .background(Paper.well, in: .rect(cornerRadius: Paper.Radius.code))
    }

    @ViewBuilder private func preview(_ data: Data) -> some View {
        let type = previewMediaType
        if type == "application/pdf", let document = PDFDocument(data: data) {
            PDFPreview(document: document)
        } else if type?.hasPrefix("image/") == true, let image = PlatformImage(data: data) {
            #if os(macOS)
            ZoomingImage(image: image, zoom: zoom, label: layer.title ?? "Image")
            #else
            Image(uiImage: image).resizable().scaledToFit().accessibilityLabel(layer.title ?? "Image")
            #endif
        } else if type == "text/markdown" {
            ScrollView {
                MarkdownText(markdown: text(data))
                    .textSelection(.enabled)
                    .frame(maxWidth: .infinity, alignment: .leading)
                    .padding(12)
            }
        } else if type?.hasPrefix("text/") == true || type == "application/json" {
            ScrollView {
                Text(formattedText(data, json: type == "application/json"))
                    .fontDesign(.monospaced)
                    .textSelection(.enabled)
                    .frame(maxWidth: .infinity, alignment: .leading)
                    .padding(12)
            }
        } else {
            unavailable
        }
    }

    private var previewMediaType: String? {
        let declared = layer.mediaType.lowercased().split(separator: ";").first.map(String.init)
        guard declared == "application/octet-stream", let title = layer.title else { return declared }
        let suffix = (title as NSString).pathExtension.lowercased()
        // Older captures can have no MIME type for Markdown on the recording machine.
        if suffix == "md" || suffix == "markdown" { return "text/markdown" }
        return UTType(filenameExtension: suffix)?.preferredMIMEType ?? declared
    }

    private var unavailable: some View {
        ContentUnavailableView("Preview unavailable", icon: "doc",
                               description: Text(layer.data == nil ? "This file's content is unavailable." : "Download the file to open it."))
    }

    private func text(_ data: Data) -> String {
        let limit = 512 * 1024
        let shown = String(decoding: data.prefix(limit), as: UTF8.self)
        return data.count > limit ? shown + "\n\nDownload the file to read the rest." : shown
    }

    private func formattedText(_ data: Data, json: Bool) -> String {
        guard json, data.count <= 512 * 1024,
              let value = try? JSONSerialization.jsonObject(with: data),
              let pretty = try? JSONSerialization.data(withJSONObject: value, options: [.prettyPrinted, .sortedKeys])
        else { return text(data) }
        return text(pretty)
    }
}

private struct PDFPreview {
    let document: PDFDocument

    @MainActor func makeView() -> PDFView {
        let view = PDFView()
        view.autoScales = true
        return view
    }
}

#if os(macOS)
extension PDFPreview: NSViewRepresentable {
    func makeNSView(context: Context) -> PDFView { makeView() }

    func updateNSView(_ view: PDFView, context: Context) {
        if view.document !== document { view.document = document }
    }
}
#else
extension PDFPreview: UIViewRepresentable {
    func makeUIView(context: Context) -> PDFView { makeView() }

    func updateUIView(_ view: PDFView, context: Context) {
        if view.document !== document { view.document = document }
    }
}
#endif
