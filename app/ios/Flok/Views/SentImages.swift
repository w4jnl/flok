// The pictures an agent sent: a row of previews in its feed, and one on the full screen to zoom.
// They are read on the agent's machine when they come into view (GET /api/log with an item), and
// kept in memory alone.
import SwiftUI

/// A feed item of pictures: the caption, and under it a preview each. The row has its height
/// before they are here, so the feed does not jump when they arrive.
struct SentImages: View {
    let item: FeedItem
    let target: Target
    @State private var opened: Opened?

    struct Opened: Identifiable { let id: Int }

    var body: some View {
        let images = item.images ?? []
        VStack(alignment: .leading, spacing: 6) {
            Text(item.text).font(.callout).textSelection(.enabled)
            ScrollView(.horizontal, showsIndicators: false) {
                HStack(spacing: 8) {
                    ForEach(images.indices, id: \.self) { i in
                        Preview(name: images[i].name, key: PictureKey(target: target, item: item.id, index: i, small: true)) { opened = Opened(id: i) }
                    }
                }
            }
        }
        .fullScreenCover(item: $opened) { o in SentImageViewer(item: item, target: target, index: o.id) }
    }

    private struct Preview: View {
        let name: String
        let key: PictureKey
        let open: () -> Void
        @Environment(Relay.self) private var relay
        @State private var image: UIImage?
        @State private var failure: String?
        @State private var attempt = 0
        private static let height: CGFloat = 180

        var body: some View {
            Button {
                if image != nil { open() } else if failure != nil { attempt += 1 }
            } label: {
                if let image {
                    Image(uiImage: image).resizable().scaledToFill()
                        .frame(width: width(image.size), height: Self.height)
                } else {
                    VStack(spacing: 6) {
                        if let failure {
                            Image(systemName: "photo.badge.exclamationmark").font(.title3)
                            Text(failure).font(.caption2).multilineTextAlignment(.center).lineLimit(5)
                        } else {
                            ProgressView()
                            Text(name).font(.caption2).lineLimit(1).truncationMode(.middle)
                        }
                    }
                    .foregroundStyle(.secondary)
                    .padding(8)
                    .frame(width: 150, height: Self.height)
                }
            }
            .buttonStyle(.plain)
            .background(Color(UIColor.secondarySystemBackground))
            .clipShape(RoundedRectangle(cornerRadius: 10))
            .overlay(RoundedRectangle(cornerRadius: 10).strokeBorder(Color.secondary.opacity(0.25)))
            .accessibilityLabel(image != nil ? "Picture \(name)" : failure.map { "\(name): \($0)" } ?? "\(name), loading")
            .accessibilityHint(image != nil ? "Opens on the full screen" : failure != nil ? "Tries again" : "")
            .task(id: attempt) {
                guard image == nil else { return }
                failure = nil
                do { image = try await relay.picture(key) } catch { if !Task.isCancelled { failure = error.localizedDescription } }
            }
        }

        /// As wide as the picture is at that height, within what leaves room for a second one.
        private func width(_ s: CGSize) -> CGFloat { min(max(Self.height * s.width / max(s.height, 1), 70), 290) }
    }
}

/// The pictures of one message on the full screen, a swipe apart.
struct SentImageViewer: View {
    let item: FeedItem
    let target: Target
    @State var index: Int
    @Environment(\.dismiss) private var dismiss
    @State private var full: [Int: UIImage] = [:]

    var body: some View {
        let images = item.images ?? []
        NavigationStack {
            TabView(selection: $index) {
                ForEach(images.indices, id: \.self) { i in
                    Page(key: PictureKey(target: target, item: item.id, index: i, small: false), name: images[i].name) { full[i] = $0 }.tag(i)
                }
            }
            .tabViewStyle(.page(indexDisplayMode: images.count > 1 ? .automatic : .never))
            .background(Color.black)
            .ignoresSafeArea(edges: .bottom)
            .navigationTitle(images.indices.contains(index) ? images[index].name : "")
            .navigationBarTitleDisplayMode(.inline)
            .toolbarBackground(.visible, for: .navigationBar)
            .toolbar {
                ToolbarItem(placement: .topBarLeading) { Button("Done") { dismiss() } }
                ToolbarItem(placement: .topBarTrailing) {
                    if let image = full[index] {
                        ShareLink(item: Image(uiImage: image), preview: SharePreview(images[index].name, image: Image(uiImage: image)))
                    }
                }
            }
        }
        .preferredColorScheme(.dark)
    }

    private struct Page: View {
        let key: PictureKey
        let name: String
        let loaded: (UIImage) -> Void
        @Environment(Relay.self) private var relay
        @State private var image: UIImage?
        @State private var failure: String?
        @State private var attempt = 0

        var body: some View {
            ZStack {
                if let shown = image ?? relay.pictureHeld(key.preview) {
                    ZoomView(image: shown).accessibilityLabel("Picture \(name)")
                }
                if let failure {
                    VStack(spacing: 10) {
                        Text(failure).font(.footnote).multilineTextAlignment(.center)
                        Button("Try again") { attempt += 1 }
                    }
                    .padding(14).background(.regularMaterial, in: RoundedRectangle(cornerRadius: 12)).padding(24)
                } else if image == nil {
                    ProgressView().padding(12).background(.regularMaterial, in: Circle())
                }
            }
            .frame(maxWidth: .infinity, maxHeight: .infinity)
            .task(id: attempt) {
                guard image == nil else { return }
                failure = nil
                do {
                    let got = try await relay.picture(key)
                    image = got
                    loaded(got)
                } catch { if !Task.isCancelled { failure = error.localizedDescription } }
            }
        }
    }
}

/// A picture that fits the screen, to pinch and drag; two taps go to its width or twice the
/// size, and back.
private struct ZoomView: UIViewRepresentable {
    let image: UIImage

    func makeUIView(context: Context) -> Zoomer { Zoomer() }
    func updateUIView(_ v: Zoomer, context: Context) { v.show(image) }

    final class Zoomer: UIScrollView, UIScrollViewDelegate {
        private let picture = UIImageView()
        private var laidOut = CGSize.zero

        init() {
            super.init(frame: .zero)
            delegate = self
            showsVerticalScrollIndicator = false
            showsHorizontalScrollIndicator = false
            contentInsetAdjustmentBehavior = .never
            picture.contentMode = .scaleAspectFit
            picture.isAccessibilityElement = false
            addSubview(picture)
            let twice = UITapGestureRecognizer(target: self, action: #selector(toggle))
            twice.numberOfTapsRequired = 2
            addGestureRecognizer(twice)
        }

        required init?(coder: NSCoder) { nil }

        func show(_ image: UIImage) {
            guard picture.image !== image else { return }
            let sharper = picture.image != nil && zoomScale > 1 // the large one came while the preview was zoomed
            picture.image = image
            if !sharper { laidOut = .zero }
            setNeedsLayout()
        }

        override func layoutSubviews() {
            super.layoutSubviews()
            guard let size = picture.image?.size, size.width > 0, size.height > 0, bounds.width > 0, bounds.height > 0 else { return }
            if laidOut != bounds.size {
                laidOut = bounds.size
                zoomScale = 1
                let fit = min(bounds.width / size.width, bounds.height / size.height)
                picture.frame = CGRect(x: 0, y: 0, width: size.width * fit, height: size.height * fit)
                contentSize = picture.frame.size
                maximumZoomScale = max(4, 2 * bounds.width / picture.frame.width, 1 / fit)
            }
            center()
        }

        func viewForZooming(in scrollView: UIScrollView) -> UIView? { picture }
        func scrollViewDidZoom(_ scrollView: UIScrollView) { center() }

        private func center() {
            let x = max(0, (bounds.width - contentSize.width) / 2), y = max(0, (bounds.height - contentSize.height) / 2)
            let inset = UIEdgeInsets(top: y, left: x, bottom: y, right: x)
            if contentInset != inset { contentInset = inset }
        }

        @objc private func toggle(_ g: UITapGestureRecognizer) {
            if zoomScale > 1.01 { return setZoomScale(1, animated: true) }
            let wide = bounds.width / max(picture.frame.width, 1)
            let to = min(wide > 1.3 ? wide : 2, maximumZoomScale)
            let at = g.location(in: picture), size = CGSize(width: bounds.width / to, height: bounds.height / to)
            zoom(to: CGRect(x: at.x - size.width / 2, y: at.y - size.height / 2, width: size.width, height: size.height), animated: true)
        }
    }
}
