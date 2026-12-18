import PhotosUI
import SwiftUI
import MycoCore
import MycoStore
import MycoUI

/// Where the workspaces' icons are kept on this device: the choice in the
/// app's defaults, a photo as a small file of its own.
enum WorkspaceIcons {
    private static let prefix = "myco-workspace-icon."

    static func load(_ id: String) -> WorkspaceIcon? {
        UserDefaults.standard.string(forKey: prefix + id).flatMap(WorkspaceIcon.init(encoded:))
    }

    static func photo(_ id: String) -> UIImage? {
        guard let url = photoURL(id), let data = try? Data(contentsOf: url) else { return nil }
        return UIImage(data: data)
    }

    /// Keeps a choice (nil: back to the workspace's own); a photo with it
    /// replaces the one kept, and a choice without one removes it.
    static func save(_ icon: WorkspaceIcon?, photo: Data?, for id: String) {
        if let icon {
            UserDefaults.standard.set(icon.encoded, forKey: prefix + id)
        } else {
            UserDefaults.standard.removeObject(forKey: prefix + id)
        }
        guard let url = photoURL(id) else { return }
        if icon?.photo == true, let photo {
            try? FileManager.default.createDirectory(at: url.deletingLastPathComponent(), withIntermediateDirectories: true)
            try? photo.write(to: url, options: .atomic)
        } else if icon?.photo != true {
            try? FileManager.default.removeItem(at: url)
        }
    }

    private static func photoURL(_ id: String) -> URL? {
        guard let base = FileManager.default.urls(for: .applicationSupportDirectory, in: .userDomainMask).first,
              let name = id.addingPercentEncoding(withAllowedCharacters: .alphanumerics) else { return nil }
        return base.appendingPathComponent("workspace-icons", isDirectory: true).appendingPathComponent(name + ".jpg")
    }

    /// A photo made into a square of 256 points, ready to keep.
    static func square(_ image: UIImage) -> Data? {
        let side = min(image.size.width, image.size.height)
        guard side > 0 else { return nil }
        let out = CGSize(width: 256, height: 256)
        let scale = 256 / side
        let drawn = CGSize(width: image.size.width * scale, height: image.size.height * scale)
        let format = UIGraphicsImageRendererFormat()
        format.scale = 1
        let small = UIGraphicsImageRenderer(size: out, format: format).image { _ in
            image.draw(in: CGRect(x: (out.width - drawn.width) / 2, y: (out.height - drawn.height) / 2, width: drawn.width, height: drawn.height))
        }
        return small.jpegData(compressionQuality: 0.86)
    }
}

/// The colours an icon is drawn in: deep, two tones each, lighter at the
/// top left.
enum WorkspaceTint {
    static let tones: [(top: UInt32, bottom: UInt32)] = [
        (0x535B6E, 0x2A2F3A),  // graphite
        (0x4486BD, 0x1E4C76),  // ocean
        (0x55977A, 0x285A45),  // pine
        (0x9068AE, 0x553770),  // plum
        (0xD08262, 0x944630),  // terracotta
        (0x44A39E, 0x1D6463),  // teal
        (0x6E78D0, 0x39408C),  // indigo
        (0xD0A24E, 0x8A621E),  // ochre
    ]

    static func gradient(_ tint: Int) -> LinearGradient {
        let tone = tones[((tint % tones.count) + tones.count) % tones.count]
        return LinearGradient(colors: [Color(hex: tone.top), Color(hex: tone.bottom)], startPoint: .topLeading, endPoint: .bottomTrailing)
    }
}

/// A workspace's face as chosen on this device.
struct WorkspaceIconView: View {
    let icon: WorkspaceIcon
    let photo: UIImage?
    let name: String
    let size: CGFloat

    var body: some View {
        let shape = RoundedRectangle(cornerRadius: size * 0.28, style: .continuous)
        ZStack {
            if icon.photo, let photo {
                Image(uiImage: photo).resizable().scaledToFill()
            } else {
                shape.fill(WorkspaceTint.gradient(icon.tint))
                Group {
                    if let mark = icon.mark {
                        Image(systemName: mark).font(.system(size: size * 0.44, weight: .semibold))
                    } else {
                        Text(WorkspaceIcon.letter(of: name)).font(.system(size: size * 0.5, weight: .semibold, design: .rounded))
                    }
                }
                .foregroundStyle(.white.opacity(0.96))
                .shadow(color: .black.opacity(0.2), radius: size / 40, y: size / 60)
            }
        }
        .frame(width: size, height: size)
        .clipShape(shape)
        // A fine light edge: the tile reads as a tile on dark and light alike.
        .overlay { shape.strokeBorder(.white.opacity(0.16), lineWidth: max(0.5, size / 56)) }
    }
}

/// Choosing a workspace's icon on this device: a colour and its letter or
/// a symbol, or a photo.
struct WorkspaceIconSheet: View {
    let record: WorkspaceRecord
    @Environment(AppModel.self) private var app
    @Environment(\.dismiss) private var dismiss
    @State private var choice = WorkspaceIcon(tint: 0)
    @State private var photo: UIImage?
    @State private var photoData: Data?
    @State private var picked: PhotosPickerItem?
    @State private var problem: String?
    @State private var ready = false

    var body: some View {
        let name = app.name(of: record)
        NavigationStack {
            ScrollView {
                VStack(alignment: .leading, spacing: Space.l) {
                    VStack(spacing: 10) {
                        WorkspaceIconView(icon: choice, photo: photo, name: name, size: 84)
                            .accessibilityHidden(true)
                        Text(name).font(.headline).foregroundStyle(MycoColor.fg).lineLimit(1)
                    }
                    .frame(maxWidth: .infinity)
                    .padding(.top, Space.s)

                    section(L("颜色", "Colour")) {
                        LazyVGrid(columns: Array(repeating: GridItem(.flexible(), spacing: 12), count: 4), spacing: 12) {
                            ForEach(0..<WorkspaceIcon.tintCount, id: \.self) { tint in
                                let on = !choice.photo && choice.tint == tint
                                Button {
                                    choice = WorkspaceIcon(tint: tint, mark: choice.mark)
                                } label: {
                                    Circle().fill(WorkspaceTint.gradient(tint))
                                        .frame(width: 44, height: 44)
                                        .overlay { if on { Image(systemName: "checkmark").font(.system(size: 15, weight: .bold)).foregroundStyle(.white) } }
                                        .padding(3)
                                        .overlay { Circle().strokeBorder(on ? MycoColor.fg : .clear, lineWidth: 2) }
                                }
                                .buttonStyle(PressScaleStyle())
                                .accessibilityLabel(L("颜色 \(tint + 1)", "Colour \(tint + 1)"))
                                .accessibilityAddTraits(on ? .isSelected : [])
                                .accessibilityIdentifier("icon.tint")
                            }
                        }
                    }

                    section(L("图案", "Mark")) {
                        LazyVGrid(columns: Array(repeating: GridItem(.flexible(), spacing: 10), count: 6), spacing: 10) {
                            ForEach([nil] + WorkspaceIcon.marks.map(Optional.some), id: \.self) { mark in
                                let on = !choice.photo && choice.mark == mark
                                Button {
                                    choice = WorkspaceIcon(tint: choice.tint, mark: mark)
                                } label: {
                                    Group {
                                        if let mark {
                                            Image(systemName: mark).font(.system(size: 18, weight: .medium))
                                        } else {
                                            Text(WorkspaceIcon.letter(of: name)).font(.system(size: 19, weight: .semibold, design: .rounded))
                                        }
                                    }
                                    .foregroundStyle(on ? MycoColor.fg : MycoColor.fg2)
                                    .frame(maxWidth: .infinity, minHeight: 46)
                                    .background(MycoColor.pill, in: RoundedRectangle(cornerRadius: 12, style: .continuous))
                                    .overlay { RoundedRectangle(cornerRadius: 12, style: .continuous).strokeBorder(on ? MycoColor.fg : .clear, lineWidth: 2) }
                                }
                                .buttonStyle(PressScaleStyle())
                                .accessibilityLabel(mark == nil ? L("首字", "First letter") : mark!)
                                .accessibilityAddTraits(on ? .isSelected : [])
                                .accessibilityIdentifier(mark == nil ? "icon.letter" : "icon.mark")
                            }
                        }
                    }

                    VStack(alignment: .leading, spacing: 12) {
                        PhotosPicker(selection: $picked, matching: .images) {
                            Label(choice.photo ? L("换一张照片", "Choose another photo") : L("用一张照片", "Use a photo"), systemImage: "photo")
                        }
                        .accessibilityIdentifier("icon.photo")
                        Button {
                            choice = .standard(for: record.id)
                            photo = nil
                            photoData = nil
                        } label: {
                            Label(L("恢复默认", "Use the default"), systemImage: "arrow.uturn.backward")
                        }
                        .accessibilityIdentifier("icon.default")
                        if let problem {
                            Text(problem).font(.footnote).foregroundStyle(MycoColor.red)
                        }
                    }
                    .font(.body)
                    .tint(MycoColor.fg)

                    Text(L("只改这台设备上的样子。", "Only how it looks on this device."))
                        .font(.footnote).foregroundStyle(MycoColor.muted)
                }
                .padding(Space.page)
            }
            .background(MycoColor.bg)
            .navigationTitle(L("工作区图标", "Workspace icon"))
            .navigationBarTitleDisplayMode(.inline)
            .toolbar {
                ToolbarItem(placement: .cancellationAction) { Button(L("取消", "Cancel")) { dismiss() } }
                ToolbarItem(placement: .confirmationAction) {
                    Button(L("完成", "Done")) {
                        let standard = choice == .standard(for: record.id)
                        app.setIcon(standard ? nil : choice, photo: photoData, for: record.id)
                        dismiss()
                    }
                    .accessibilityIdentifier("icon.done")
                }
            }
            .onAppear {
                guard !ready else { return }
                ready = true
                choice = app.icon(of: record.id)
                photo = app.photo(of: record.id)
            }
            .onChange(of: picked) { _, item in
                guard let item else { return }
                Task { await take(item) }
            }
        }
        .presentationDetents([.large])
    }

    private func section(_ title: String, @ViewBuilder content: () -> some View) -> some View {
        VStack(alignment: .leading, spacing: 10) {
            Text(title).font(.footnote.weight(.semibold)).foregroundStyle(MycoColor.muted)
            content()
        }
    }

    private func take(_ item: PhotosPickerItem) async {
        problem = nil
        guard let data = try? await item.loadTransferable(type: Data.self), let image = UIImage(data: data),
              let square = WorkspaceIcons.square(image), let small = UIImage(data: square) else {
            problem = L("这张照片读不出来。", "This photo could not be read.")
            return
        }
        photo = small
        photoData = square
        choice = WorkspaceIcon(tint: choice.tint, mark: choice.mark, photo: true)
    }
}
