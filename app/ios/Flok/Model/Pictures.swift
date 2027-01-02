// The pictures agents sent, in memory: what was looked at is there at once the second time, and
// gone with the app. A few are fetched at a time, each one only once.
import UIKit

struct PictureKey: Hashable, Sendable {
    var target: Target
    var item: String
    var index: Int
    var small: Bool

    /// The same picture as the feed shows it.
    var preview: PictureKey { PictureKey(target: target, item: item, index: index, small: true) }
}

enum PictureError: LocalizedError {
    case old, unreadable
    var errorDescription: String? {
        switch self {
        case .old: "The relay or the flok there is too old for pictures: update it."
        case .unreadable: "The picture cannot be shown here."
        }
    }
}

@MainActor
final class Pictures {
    private var held: [PictureKey: UIImage] = [:]
    private var order: [PictureKey] = [] // the one looked at last is last
    private var running: [PictureKey: Task<UIImage, Error>] = [:]
    private var busy = 0
    private var waiting: [CheckedContinuation<Void, Never>] = []
    private let most: Int
    private let atOnce: Int

    init(most: Int = 60, atOnce: Int = 2) {
        self.most = most
        self.atOnce = atOnce
    }

    func held(_ k: PictureKey) -> UIImage? { held[k] }

    func get(_ k: PictureKey, fetch: @escaping @MainActor () async throws -> UIImage) async throws -> UIImage {
        if let image = held[k] {
            touch(k)
            return image
        }
        if let task = running[k] { return try await task.value }
        let task = Task {
            await enter()
            defer { leave() }
            return try await fetch()
        }
        running[k] = task
        defer { if running[k] == task { running[k] = nil } }
        let image = try await task.value
        if running[k] == task { // not cleared meanwhile
            held[k] = image
            touch(k)
        }
        return image
    }

    func clear() {
        held = [:]
        order = []
        running = [:]
    }

    private func touch(_ k: PictureKey) {
        order.removeAll { $0 == k }
        order.append(k)
        // a large one is some 16 MB decoded: only the last few stay, the previews longer
        let large = order.filter { !$0.small }
        for old in large.dropLast(4) + order.dropLast(most) {
            held[old] = nil
            order.removeAll { $0 == old }
        }
    }

    private func enter() async {
        if busy < atOnce { busy += 1; return }
        await withCheckedContinuation { waiting.append($0) } // leave() hands its place on
    }

    private func leave() {
        if waiting.isEmpty { busy -= 1 } else { waiting.removeFirst().resume() }
    }
}
