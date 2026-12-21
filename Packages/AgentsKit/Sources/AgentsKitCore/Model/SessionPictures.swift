import Foundation

/// A picture a session's chat holds, for Compare Before and After (#9654).
///
/// Only a picture with its own bytes: one the person attached, one an agent sent in a
/// reply, one a tool call gave back. A picture at a remote address is not loaded (071
/// FR-030), so it is not offered either. The bytes are the chat's own, so the compare view
/// shows nothing the chat does not already show.
public struct SessionPicture: Identifiable, Hashable, Sendable {
    /// Its place among the session's pictures, from 0.
    public var id: Int
    public var data: Data
    public var mimeType: String
    /// The entry it is in, to go back to it in the chat.
    public var entryID: UUID
    public var from: Source

    public enum Source: String, Hashable, Sendable {
        case person, agent, tool
    }

    /// Its name in a picker: "Picture 3 · from you".
    public var name: String {
        let whose: String
        switch from {
        case .person: whose = "from you"
        case .agent: whose = "from the agent"
        case .tool: whose = "from a tool"
        }
        return "Picture \(id + 1) · \(whose)"
    }
}

public enum SessionPictures {
    /// The pictures in `items`, in the order the chat draws them. A picture sent twice is
    /// kept once, at its first place: a tool call's update repeats what it carried.
    public static func collect(_ items: [TranscriptItem]) -> [SessionPicture] {
        var found: [SessionPicture] = []
        var seen = Set<Data>()
        func add(_ blocks: [ContentBlock], _ entryID: UUID, _ from: SessionPicture.Source) {
            for case .image(let data, let mimeType, _) in blocks
            where !data.isEmpty && mimeType.lowercased().hasPrefix("image/") && seen.insert(data).inserted {
                found.append(SessionPicture(id: found.count, data: data, mimeType: mimeType,
                                            entryID: entryID, from: from))
            }
        }
        for item in items {
            switch item {
            case .entry(let entry):
                switch entry.kind {
                case .userMessage(_, let blocks, _): add(blocks, entry.id, .person)
                case .agentMessage(_, _, let blocks, _): add(blocks, entry.id, .agent)
                case .toolCall(let call), .toolCallUpdate(let call): add(call.pictureBlocks, entry.id, .tool)
                default: break
                }
            case .toolRun(let id, let calls):
                for call in calls { add(call.pictureBlocks, id, .tool) }
            }
        }
        return found
    }

    /// The Before for a picture chosen as After: the one just before it, else the one just
    /// after it. Nil when the session has no other picture.
    public static func before(_ after: SessionPicture, in pictures: [SessionPicture]) -> SessionPicture? {
        guard pictures.count > 1 else { return nil }
        let index = pictures.firstIndex { $0.id == after.id } ?? 0
        return index > 0 ? pictures[index - 1] : pictures[index + 1]
    }
}

private extension ToolCall {
    var pictureBlocks: [ContentBlock] {
        content.compactMap { if case .content(let block) = $0 { block } else { nil } }
    }
}
