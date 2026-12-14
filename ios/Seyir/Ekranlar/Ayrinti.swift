import SwiftUI

/// İçerik sayfası: açıklama, (dizide) sezon ve bölümler, kaynaklar.
struct DetailView: View {
    let item: MetaPreview
    @EnvironmentObject var core: Core
    @State private var meta: Meta?
    @State private var error: String?
    @State private var season: Int = 1
    @State private var lib: LibItem?
    @State private var streamsFor: StreamTarget?

    var body: some View {
        ScrollView {
            VStack(alignment: .leading, spacing: 18) {
                header
                if let e = error { Text(e).foregroundStyle(.red) }
                if let m = meta {
                    if isSeries(m) { episodes(m) } else { movieActions(m) }
                } else if error == nil {
                    ProgressView().frame(maxWidth: .infinity).padding()
                }
            }
            .padding(.bottom, 40)
        }
        .ignoresSafeArea(edges: .top)
        .navigationBarTitleDisplayMode(.inline)
        .toolbar {
            Button { Task { await toggleLibrary() } } label: {
                Label(lib?.inLibrary == true ? "Kütüphanede" : "Kütüphaneye ekle",
                      systemImage: lib?.inLibrary == true ? "bookmark.fill" : "bookmark")
            }
        }
        .sheet(item: $streamsFor) { t in StreamsSheet(target: t) }
        .task { await load() }
    }

    private var shown: MetaPreview { meta?.preview ?? item }

    private var header: some View {
        ZStack(alignment: .bottomLeading) {
            AsyncImage(url: URL(string: shown.background ?? shown.poster ?? "")) { p in
                if case .success(let img) = p { img.resizable().scaledToFill() } else { Color.card }
            }
            .frame(height: 380)
            .frame(maxWidth: .infinity)
            .clipped()
            .overlay(LinearGradient(colors: [.clear, .black.opacity(0.95)], startPoint: .center, endPoint: .bottom))
            HStack(alignment: .bottom, spacing: 18) {
                PosterCard(item: shown, width: 120).allowsHitTesting(false)
                VStack(alignment: .leading, spacing: 8) {
                    Text(shown.name).font(.largeTitle.bold()).lineLimit(2)
                    HStack(spacing: 10) {
                        if let r = shown.releaseInfo { Text(r) }
                        if let r = meta?.runtime { Text(r) }
                        if let r = shown.imdbRating, !r.isEmpty { Label(r, systemImage: "star.fill").foregroundStyle(.yellow) }
                    }
                    .font(.callout).foregroundStyle(.secondary)
                    if let g = shown.genres, !g.isEmpty { Text(g.prefix(4).joined(separator: " · ")).font(.callout).foregroundStyle(.secondary) }
                    if let d = shown.description { Text(d).font(.callout).lineLimit(5) }
                }
            }
            .padding()
        }
    }

    private func isSeries(_ m: Meta) -> Bool { (m.videos ?? []).count > 1 || m.type == "series" }

    private func movieActions(_ m: Meta) -> some View {
        HStack {
            Button { openMovie(m) } label: {
                Label(resumeLabel(for: movieVideoId(m)) ?? "Kaynakları göster", systemImage: "play.fill")
                    .frame(minWidth: 220)
            }
            .buttonStyle(.borderedProminent).controlSize(.large)
        }
        .padding(.horizontal)
    }

    private func movieVideoId(_ m: Meta) -> String { m.videos?.first?.id ?? m.id }

    private func openMovie(_ m: Meta) {
        let vid: String = movieVideoId(m)
        streamsFor = StreamTarget(meta: m.preview, videoId: vid, title: m.name, startMs: resumeItem(vid)?.timeOffset ?? 0)
    }

    private func resumeLabel(for videoId: String) -> String? {
        guard let l = lib, l.videoId == videoId, l.timeOffset > 0 else { return nil }
        return "\(clock(l.timeOffset))'dan devam et"
    }

    private func episodes(_ m: Meta) -> some View {
        let vids = m.videos ?? []
        let seasons: [Int] = seasonList(vids)
        return VStack(alignment: .leading, spacing: 12) {
            if seasons.count > 1 {
                ScrollView(.horizontal, showsIndicators: false) {
                    HStack {
                        ForEach(seasons, id: \.self) { s in
                            Button(s == 0 ? "Özel" : "\(s). sezon") { season = s }
                                .buttonStyle(.bordered)
                                .tint(s == season ? Color.accent : Color.gray)
                        }
                    }
                    .padding(.horizontal)
                }
            }
            LazyVStack(spacing: 10) {
                ForEach(shownVideos(vids, single: seasons.count <= 1)) { v in
                    Button { openEpisode(m, v) } label: { EpisodeRow(video: v, resume: resumeItem(v.id)) }
                        .buttonStyle(.plain)
                }
            }
            .padding(.horizontal)
        }
        .onAppear {
            if let last = lib?.videoId, let v = vids.first(where: { $0.id == last }) { season = v.season ?? season }
            else if !seasons.contains(season), let f = seasons.first { season = f }
        }
    }

    /// Sezonlar artan sırada; "özel" bölümler (0) en sonda.
    private func seasonList(_ vids: [Video]) -> [Int] {
        let all: Set<Int> = Set(vids.map { $0.season ?? 0 })
        let normal: [Int] = all.filter { $0 > 0 }.sorted()
        return all.contains(0) ? normal + [0] : normal
    }

    private func shownVideos(_ vids: [Video], single: Bool) -> [Video] {
        single ? vids : vids.filter { ($0.season ?? 0) == season }
    }

    private func resumeItem(_ videoId: String) -> LibItem? {
        lib?.videoId == videoId ? lib : nil
    }

    private func openEpisode(_ m: Meta, _ v: Video) {
        let title: String = "\(m.name) · S\(v.season ?? 0)B\(v.episode ?? 0)"
        let start: Int = resumeItem(v.id)?.timeOffset ?? 0
        streamsFor = StreamTarget(meta: m.preview, videoId: v.id, title: title, startMs: start)
    }

    private func load() async {
        do {
            async let m: Meta = core.get("/api/meta", ["type": item.type, "id": item.id])
            async let l: Library? = try? core.get("/api/library")
            let (mm, ll) = try await (m, l)
            lib = ll.flatMap { x in (x.library + x.resume).first { $0.id == item.id } }
            meta = mm
        } catch {
            self.error = error.localizedDescription
        }
    }

    private func toggleLibrary() async {
        struct Body: Encodable { let id, type, name, poster: String; let add: Bool }
        let s = shown
        if let r: LibItem = try? await core.post("/api/library", Body(id: s.id, type: s.type, name: s.name, poster: s.poster ?? "", add: !(lib?.inLibrary ?? false))) {
            lib = r
        }
    }
}

struct EpisodeRow: View {
    let video: Video
    let resume: LibItem?

    var body: some View {
        HStack(spacing: 14) {
            AsyncImage(url: URL(string: video.thumbnail ?? "")) { p in
                if case .success(let img) = p { img.resizable().scaledToFill() } else { Color.card }
            }
            .frame(width: 160, height: 90)
            .clipShape(RoundedRectangle(cornerRadius: 8))
            VStack(alignment: .leading, spacing: 4) {
                Text(video.label).font(.headline).lineLimit(1)
                if let o = video.overview { Text(o).font(.caption).foregroundStyle(.secondary).lineLimit(2) }
                if let r = resume, r.timeOffset > 0 {
                    ProgressView(value: r.progress).tint(.accent).frame(maxWidth: 200)
                }
            }
            Spacer()
            Image(systemName: "play.circle").font(.title2).foregroundStyle(.secondary)
        }
        .padding(10)
        .background(Color.card, in: RoundedRectangle(cornerRadius: 12))
        .contentShape(Rectangle())
    }
}

/// Kaynak listesi neyin için açıldı.
struct StreamTarget: Identifiable {
    let meta: MetaPreview
    let videoId: String
    let title: String
    let startMs: Int
    var id: String { videoId }
}

/// Bütün eklentilerden gelen kaynaklar, eklentiye göre gruplu.
struct StreamsSheet: View {
    let target: StreamTarget
    @EnvironmentObject var core: Core
    @Environment(\.play) private var play
    @Environment(\.dismiss) private var dismiss
    @State private var state: Load<[StreamGroup]> = .loading
    @State private var subs: [Subtitle] = []

    var body: some View {
        NavigationStack {
            Group {
                switch state {
                case .loading: ProgressView("Kaynaklar aranıyor…")
                case .failed(let e): ContentUnavailable(title: "Kaynaklar alınamadı", message: e) { Task { await load() } }
                case .ready(let groups) where groups.allSatisfy({ $0.streams.isEmpty }):
                    ContentUnavailable(title: "Kaynak yok", message: groups.compactMap(\.error).first ?? "Eklentilerin bu içerik için bir şey bulamadı.", systemImage: "tray")
                case .ready(let groups):
                    List {
                        ForEach(groups.filter { !$0.streams.isEmpty }) { g in
                            Section(g.addon) {
                                ForEach(g.streams) { s in
                                    Button { start(s) } label: { StreamRow(stream: s) }
                                }
                            }
                        }
                    }
                }
            }
            .navigationTitle(target.title)
            .navigationBarTitleDisplayMode(.inline)
            .toolbar { Button("Kapat") { dismiss() } }
        }
        .task { await load() }
    }

    /// Sezonlar artan sırada; "özel" bölümler (0) en sonda.
    private func seasonList(_ vids: [Video]) -> [Int] {
        let all: Set<Int> = Set(vids.map { $0.season ?? 0 })
        let normal: [Int] = all.filter { $0 > 0 }.sorted()
        return all.contains(0) ? normal + [0] : normal
    }

    private func shownVideos(_ vids: [Video], single: Bool) -> [Video] {
        single ? vids : vids.filter { ($0.season ?? 0) == season }
    }

    private func resumeItem(_ videoId: String) -> LibItem? {
        lib?.videoId == videoId ? lib : nil
    }

    private func openEpisode(_ m: Meta, _ v: Video) {
        let title: String = "\(m.name) · S\(v.season ?? 0)B\(v.episode ?? 0)"
        let start: Int = resumeItem(v.id)?.timeOffset ?? 0
        streamsFor = StreamTarget(meta: m.preview, videoId: v.id, title: title, startMs: start)
    }

    private func load() async {
        state = .loading
        do {
            async let g: [StreamGroup] = core.get("/api/streams", ["type": target.meta.type, "id": target.videoId])
            async let s: [Subtitle]? = try? core.get("/api/subtitles", ["type": target.meta.type, "id": target.videoId])
            let (gg, ss) = try await (g, s)
            subs = ss ?? []
            state = .ready(gg)
        } catch {
            state = .failed(error.localizedDescription)
        }
    }

    private func start(_ s: PlayStream) {
        let req = PlayRequest(stream: s, meta: target.meta, videoId: target.videoId, title: target.title,
                              startMs: target.startMs, subtitles: (s.subtitles ?? []) + subs)
        dismiss()
        DispatchQueue.main.asyncAfter(deadline: .now() + 0.35) { play(req) }
    }
}

struct StreamRow: View {
    let stream: PlayStream

    var body: some View {
        HStack(alignment: .top, spacing: 12) {
            Text(stream.badge)
                .font(.caption.bold()).multilineTextAlignment(.center)
                .frame(width: 90).padding(.vertical, 6)
                .background(Color.accent.opacity(0.25), in: RoundedRectangle(cornerRadius: 6))
            VStack(alignment: .leading, spacing: 3) {
                ForEach(Array(stream.lines.enumerated()), id: \.offset) { i, l in
                    Text(l).font(i == 0 ? .callout : .caption).foregroundStyle(i == 0 ? Color.primary : Color.secondary).lineLimit(i == 0 ? 2 : 1)
                }
            }
            Spacer(minLength: 0)
        }
        .foregroundStyle(.primary)
    }
}
