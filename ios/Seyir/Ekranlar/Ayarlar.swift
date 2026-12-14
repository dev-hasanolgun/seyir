import SwiftUI

struct SettingsView: View {
    @EnvironmentObject var core: Core
    @State private var settings: EngineSettings?
    @State private var saved: EngineSettings?
    @State private var addons: [AddonInfo] = []
    @State private var error: String?

    struct AddonInfo: Decodable, Identifiable {
        let id: String
        let name: String
        let description: String?
    }

    var body: some View {
        Form {
            Section {
                LabeledContent("Hesap", value: core.email ?? "Stremio")
                Button("Çıkış yap", role: .destructive) { Task { await core.logout() } }
            }
            if let s = settings {
                Section {
                    Picker("Yükleme sınırı", selection: binding(\.uploadKbps, s)) {
                        Text("Kapalıya yakın (100 kbit/s)").tag(100)
                        Text("1 Mbit/s").tag(1000)
                        Text("2 Mbit/s").tag(2000)
                        Text("5 Mbit/s").tag(5000)
                        Text("Sınırsız").tag(0)
                    }
                    Picker("Önbellek", selection: binding(\.cacheMB, s)) {
                        Text("5 GB").tag(5000)
                        Text("10 GB").tag(10_000)
                        Text("20 GB").tag(20_000)
                        Text("40 GB").tag(40_000)
                    }
                } header: { Text("Torrent") } footer: {
                    Text("Torrent izlerken başkalarına da yüklenir; sınır bunu kısar. Önbellek dolunca en eski videolar silinir. Uygulama her açılışta önbelleği temizler.")
                }
            }
            Section("Eklentiler") {
                if addons.isEmpty { Text("Yükleniyor…").foregroundStyle(.secondary) }
                ForEach(addons) { a in
                    VStack(alignment: .leading, spacing: 2) {
                        Text(a.name)
                        if let d = a.description { Text(d).font(.caption).foregroundStyle(.secondary).lineLimit(2) }
                    }
                }
                Text("Eklenti eklemek ya da çıkarmak için Stremio'nun web sitesini (web.stremio.com) kullan; burada kendiliğinden görünür.")
                    .font(.caption).foregroundStyle(.secondary)
            }
            if let e = error { Section { Text(e).foregroundStyle(.red) } }
            Section { LabeledContent("Sürüm", value: Bundle.main.infoDictionary?["CFBundleShortVersionString"] as? String ?? "?") }
        }
        .navigationTitle("Ayarlar")
        .task {
            settings = try? await core.get("/api/settings")
            saved = settings
            addons = (try? await core.get("/api/addons", ["refresh": "1"])) ?? []
        }
        .onChange(of: settings) { s in
            guard let s, s != saved else { return }
            Task {
                do { saved = try await core.post("/api/settings", s, method: "PUT"); error = nil }
                catch { self.error = error.localizedDescription }
            }
        }
    }

    private func binding(_ k: WritableKeyPath<EngineSettings, Int>, _ s: EngineSettings) -> Binding<Int> {
        Binding(get: { settings?[keyPath: k] ?? s[keyPath: k] }, set: { settings?[keyPath: k] = $0 })
    }
}
