import SwiftUI
import AVFoundation
import MobileVLCKit

/// VLC ile oynatma: MKV, AC3/DTS ve gömülü altyazılar dönüştürmeden açılır.
@MainActor
final class PlayerModel: NSObject, ObservableObject, VLCMediaPlayerDelegate {
    let request: PlayRequest
    let player = VLCMediaPlayer()

    @Published var isPlaying = false
    @Published var timeMs = 0
    @Published var lengthMs = 0
    @Published var buffering = true
    @Published var failed: String?
    @Published var audioTracks: [Track] = []
    @Published var currentAudio: Int32 = -1
    @Published var subtitleTracks: [Track] = []
    @Published var currentSubtitle: Int32 = -1
    @Published var stat: EngineStat?

    private var started = false
    private var lastSavedAt = 0
    private var lastSaveClock = Date()
    private var timers: [Timer] = []

    init(request: PlayRequest) {
        self.request = request
        super.init()
        player.delegate = self
    }

    func start(on view: UIView) {
        guard !started, let u = request.stream.playUrl.flatMap(URL.init(string:)) else {
            if request.stream.playUrl == nil { failed = "Bu kaynak oynatılamıyor." }
            return
        }
        started = true
        try? AVAudioSession.sharedInstance().setCategory(.playback, mode: .moviePlayback)
        try? AVAudioSession.sharedInstance().setActive(true)
        UIApplication.shared.isIdleTimerDisabled = true
        let media = VLCMedia(url: u)
        media.addOption(":network-caching=\(request.stream.isTorrent ? 6000 : 3000)")
        if request.startMs > 5000 { media.addOption(":start-time=\(request.startMs / 1000 - 3)") }
        player.drawable = view
        player.media = media
        player.play()
        lastSavedAt = request.startMs
        timers.append(Timer.scheduledTimer(withTimeInterval: 20, repeats: true) { [weak self] _ in
            Task { @MainActor in await self?.save() }
        })
        if request.stream.isTorrent {
            timers.append(Timer.scheduledTimer(withTimeInterval: 2, repeats: true) { [weak self] _ in
                Task { @MainActor in await self?.refreshStat() }
            })
        }
    }

    func stop() async {
        timers.forEach { $0.invalidate() }
        timers = []
        await save()
        player.stop()
        UIApplication.shared.isIdleTimerDisabled = false
    }

    /// Tanılama için oynatıcının o anki durumu.
    func describe() -> String {
        [
            "VLC: \(VLCMediaPlayerStateToString(player.state) ?? "?"), oynuyor: \(player.isPlaying), bekliyor: \(buffering)",
            "Konum: \(clock(timeMs)) / \(clock(lengthMs)), başlangıç: \(clock(request.startMs))",
            "Kaynak: \(request.stream.lines.first ?? "?")",
            "Adres: \(request.stream.playUrl.map { u in u.replacingOccurrences(of: #"127\.0\.0\.1:\d+/[0-9a-f]+"#, with: "yerel", options: .regularExpression) } ?? "-")",
            failed.map { "Hata: \($0)" } ?? "",
        ].filter { !$0.isEmpty }.joined(separator: "\n")
    }

    func togglePlay() { player.isPlaying ? player.pause() : player.play() }
    func jump(_ sec: Int32) { sec > 0 ? player.jumpForward(sec) : player.jumpBackward(-sec) }
    func seek(fraction: Double) { player.position = Float(min(max(fraction, 0), 0.999)) }

    func selectAudio(_ i: Int32) { player.currentAudioTrackIndex = i; currentAudio = i }
    func selectSubtitle(_ i: Int32) { player.currentVideoSubTitleIndex = i; currentSubtitle = i }
    func addSubtitle(_ s: Subtitle) {
        guard let u = URL(string: s.url) else { return }
        _ = player.addPlaybackSlave(u, type: .subtitle, enforce: true)
        Task { @MainActor [weak self] in
            try? await Task.sleep(nanoseconds: 1_500_000_000)
            self?.readTracks()
        }
    }

    // MARK: VLCMediaPlayerDelegate

    nonisolated func mediaPlayerStateChanged(_ aNotification: Notification) {
        Task { @MainActor in self.stateChanged() }
    }

    nonisolated func mediaPlayerTimeChanged(_ aNotification: Notification) {
        Task { @MainActor in
            self.timeMs = Int(self.player.time.intValue)
            if let l = self.player.media?.length.intValue, l > 0 { self.lengthMs = Int(l) }
            if self.buffering, self.player.isPlaying { self.buffering = false }
        }
    }

    private func stateChanged() {
        isPlaying = player.isPlaying
        switch player.state {
        case .buffering, .opening: buffering = !player.isPlaying
        case .playing: buffering = false; readTracks()
        case .error: failed = "Video açılamadı. Başka bir kaynak dene."
        case .ended, .stopped:
            // hiç oynamadan bittiyse kaynak boş yanıt verdi demektir: sonsuz "yükleniyor" yerine hata
            if timeMs < 1000 && lengthMs == 0 && failed == nil {
                failed = "Video açılamadı (kaynak veri vermedi). Başka bir kaynak dene; sorun sürerse steteskop simgesinden tanılamayı paylaş."
            } else if player.state == .ended {
                Task { await save(ended: true) }
            }
        default: break
        }
    }

    private func readTracks() {
        func pairs(_ idx: [Any]?, _ names: [Any]?) -> [Track] {
            let i = (idx ?? []).compactMap { ($0 as? NSNumber)?.int32Value }
            let n = (names ?? []).map { "\($0)" }
            return zip(i, n).map { Track(id: $0, name: $1) }
        }
        audioTracks = pairs(player.audioTrackIndexes, player.audioTrackNames)
        subtitleTracks = pairs(player.videoSubTitlesIndexes, player.videoSubTitlesNames)
        currentAudio = player.currentAudioTrackIndex
        currentSubtitle = player.currentVideoSubTitleIndex
    }

    private func refreshStat() async {
        guard let h = request.stream.infoHash?.lowercased() else { return }
        let all: [EngineStat] = (try? await Core.shared.get("/api/stats")) ?? []
        stat = all.first { $0.hash == h }
    }

    /// Kaldığı yeri Stremio hesabına yazar ("İzlemeye devam et" her cihazda görünür).
    private func save(ended: Bool = false) async {
        guard lengthMs > 0 else { return }
        let offset = ended ? lengthMs : timeMs
        let watched = max(0, Int(Date().timeIntervalSince(lastSaveClock) * 1000))
        guard abs(offset - lastSavedAt) > 3000 || ended else { return }
        struct Body: Encodable {
            let id, type, name, poster, videoId: String
            let timeOffset, duration, watched: Int
        }
        let m = request.meta
        let b = Body(id: m.id, type: m.type, name: m.name, poster: m.poster ?? "", videoId: request.videoId,
                     timeOffset: offset, duration: lengthMs, watched: isPlaying ? min(watched, 30_000) : 0)
        if (try? await Core.shared.post("/api/progress", b) as LibItem) != nil {
            lastSavedAt = offset
            lastSaveClock = Date()
        }
    }
}

struct Track: Identifiable {
    let id: Int32
    let name: String
}

/// VLC'nin çizdiği yüzey.
struct VideoSurface: UIViewRepresentable {
    let model: PlayerModel
    func makeUIView(context: Context) -> UIView {
        let v = UIView()
        v.backgroundColor = .black
        Task { @MainActor in model.start(on: v) }
        return v
    }
    func updateUIView(_ uiView: UIView, context: Context) {}
}

struct PlayerView: View {
    @StateObject private var model: PlayerModel
    @Environment(\.dismiss) private var dismiss
    @State private var controls = true
    @State private var hideTask: Task<Void, Never>?
    @State private var dragging: Double?
    @State private var diagnostics = false

    init(request: PlayRequest) {
        _model = StateObject(wrappedValue: PlayerModel(request: request))
    }

    var body: some View {
        ZStack {
            Color.black.ignoresSafeArea()
            VideoSurface(model: model).ignoresSafeArea()
            if model.buffering && model.failed == nil {
                VStack(spacing: 10) {
                    ProgressView().controlSize(.large)
                    Text(model.timeMs == 0 && model.request.stream.isTorrent ? "Torrent açılıyor…" : "Yükleniyor…")
                    if let s = model.stat { Text("\(s.peers) eş (\(s.known ?? 0) adres) · \(mbps(s.downBps))").font(.caption).foregroundStyle(.secondary) }
                }
                .padding(20)
                .background(.black.opacity(0.5), in: RoundedRectangle(cornerRadius: 14))
            }
            if let f = model.failed {
                ContentUnavailable(title: "Oynatılamadı", message: f, systemImage: "exclamationmark.triangle")
            }
            if controls { overlay.transition(.opacity) }
        }
        .contentShape(Rectangle())
        .onTapGesture { withAnimation(.easeOut(duration: 0.2)) { controls.toggle() }; scheduleHide() }
        .statusBarHidden(!controls)
        .persistentSystemOverlays(.hidden)
        .onAppear { scheduleHide() }
        .sheet(isPresented: $diagnostics) {
            NavigationStack {
                DiagnosticsView(extra: { model.describe() })
                    .toolbar { ToolbarItem(placement: .cancellationAction) { Button("Kapat") { diagnostics = false } } }
            }
        }
    }

    private var overlay: some View {
        VStack {
            HStack(alignment: .top) {
                Button { close() } label: { Image(systemName: "xmark").font(.title2.bold()).padding(12) }
                VStack(alignment: .leading, spacing: 2) {
                    Text(model.request.title).font(.headline).lineLimit(1)
                    if let s = model.stat {
                        Text("\(s.peers) eş (\(s.known ?? 0) adres) · ↓ \(mbps(s.downBps)) · ↑ \(mbps(s.upBps))").font(.caption).foregroundStyle(.secondary)
                    }
                }
                .padding(.top, 10)
                Spacer()
                Button { diagnostics = true } label: { Image(systemName: "stethoscope").font(.title2).padding(12) }
                audioMenu
                subtitleMenu
            }
            Spacer()
            HStack(spacing: 60) {
                Button { model.jump(-10) } label: { Image(systemName: "gobackward.10") }
                Button { model.togglePlay() } label: { Image(systemName: model.isPlaying ? "pause.fill" : "play.fill").font(.system(size: 54)) }
                Button { model.jump(30) } label: { Image(systemName: "goforward.30") }
            }
            .font(.system(size: 36))
            Spacer()
            VStack(spacing: 6) {
                Slider(value: Binding(
                    get: { dragging ?? (model.lengthMs > 0 ? Double(model.timeMs) / Double(model.lengthMs) : 0) },
                    set: { dragging = $0 }
                ), in: 0...1) { editing in
                    if !editing, let d = dragging { model.seek(fraction: d); dragging = nil }
                    scheduleHide()
                }
                HStack {
                    Text(clock(dragging.map { Int($0 * Double(model.lengthMs)) } ?? model.timeMs))
                    Spacer()
                    Text(clock(model.lengthMs))
                }
                .font(.caption.monospacedDigit()).foregroundStyle(.secondary)
            }
            .padding(.horizontal, 24).padding(.bottom, 16)
        }
        .foregroundStyle(.white)
        .background(LinearGradient(colors: [.black.opacity(0.7), .clear, .clear, .black.opacity(0.7)], startPoint: .top, endPoint: .bottom).ignoresSafeArea())
    }

    private var audioMenu: some View {
        Menu {
            ForEach(model.audioTracks) { t in
                Button { model.selectAudio(t.id) } label: { check(t.name, t.id == model.currentAudio) }
            }
        } label: { Image(systemName: "speaker.wave.2").font(.title2).padding(12) }
        .disabled(model.audioTracks.count < 2)
    }

    private var subtitleMenu: some View {
        Menu {
            Section("Videodaki") {
                ForEach(model.subtitleTracks) { t in
                    Button { model.selectSubtitle(t.id) } label: { check(t.id == -1 ? "Kapalı" : t.name, t.id == model.currentSubtitle) }
                }
            }
            let byLang = Dictionary(grouping: model.request.subtitles, by: \.lang)
            if !byLang.isEmpty {
                Section("Eklentilerden") {
                    ForEach(byLang.keys.sorted { langRank($0) < langRank($1) }, id: \.self) { lang in
                        Menu(langName(lang)) {
                            ForEach(Array(byLang[lang]!.prefix(10).enumerated()), id: \.offset) { i, s in
                                Button("\(langName(lang)) \(i + 1)") { model.addSubtitle(s) }
                            }
                        }
                    }
                }
            }
        } label: { Image(systemName: "captions.bubble").font(.title2).padding(12) }
    }

    private func check(_ title: String, _ on: Bool) -> some View {
        if on { return AnyView(Label(title, systemImage: "checkmark")) }
        return AnyView(Text(title))
    }

    private func scheduleHide() {
        hideTask?.cancel()
        hideTask = Task {
            try? await Task.sleep(nanoseconds: 4_000_000_000)
            if !Task.isCancelled && model.isPlaying && dragging == nil { withAnimation { controls = false } }
        }
    }

    private func close() {
        Task {
            await model.stop()
            dismiss()
        }
    }
}

private let langNames: [String: String] = [
    "tur": "Türkçe", "tr": "Türkçe", "eng": "İngilizce", "en": "İngilizce", "ger": "Almanca", "deu": "Almanca",
    "fre": "Fransızca", "fra": "Fransızca", "spa": "İspanyolca", "ita": "İtalyanca", "rus": "Rusça", "ara": "Arapça",
    "por": "Portekizce", "pob": "Portekizce (BR)", "jpn": "Japonca", "kor": "Korece", "chi": "Çince", "zho": "Çince",
]

private func langName(_ l: String) -> String { langNames[l.lowercased()] ?? l }
private func langRank(_ l: String) -> Int {
    switch l.lowercased() { case "tur", "tr": return 0; case "eng", "en": return 1; default: return 2 }
}
