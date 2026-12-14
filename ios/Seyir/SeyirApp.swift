import SwiftUI

@main
struct SeyirApp: App {
    @StateObject private var core = Core.shared

    var body: some Scene {
        WindowGroup {
            Group {
                if let e = core.startError {
                    ContentUnavailable(title: "Çekirdek açılamadı", message: e, systemImage: "exclamationmark.triangle")
                } else if core.authKey == nil {
                    LoginView()
                } else {
                    RootView()
                }
            }
            .environmentObject(core)
            .preferredColorScheme(.dark)
            .tint(.accent)
        }
    }
}

extension Color {
    static let accent = Color(red: 0.55, green: 0.45, blue: 1.0)
    static let card = Color(white: 0.12)
}

/// Sekmeler: Ana sayfa, Ara, Kütüphane, Ayarlar. Oynatıcı tam ekran açılır.
struct RootView: View {
    @State private var playing: PlayRequest?

    var body: some View {
        TabView {
            NavigationStack { HomeView() }
                .tabItem { Label("Ana sayfa", systemImage: "house") }
            NavigationStack { SearchView() }
                .tabItem { Label("Ara", systemImage: "magnifyingglass") }
            NavigationStack { LibraryView() }
                .tabItem { Label("Kütüphane", systemImage: "books.vertical") }
            NavigationStack { SettingsView() }
                .tabItem { Label("Ayarlar", systemImage: "gearshape") }
        }
        .environment(\.play, { playing = $0 })
        .fullScreenCover(item: $playing) { req in
            PlayerView(request: req)
        }
    }
}

// Herhangi bir ekrandan oynatıcı açmak için.
private struct PlayKey: EnvironmentKey {
    static let defaultValue: (PlayRequest) -> Void = { _ in }
}

extension EnvironmentValues {
    var play: (PlayRequest) -> Void {
        get { self[PlayKey.self] }
        set { self[PlayKey.self] = newValue }
    }
}

/// iOS 16'da ContentUnavailableView yok; aynı görünüm.
struct ContentUnavailable: View {
    let title: String
    var message: String? = nil
    var systemImage: String = "film"
    var retry: (() -> Void)? = nil

    var body: some View {
        VStack(spacing: 12) {
            Image(systemName: systemImage).font(.system(size: 44)).foregroundStyle(.secondary)
            Text(title).font(.title3.bold())
            if let m = message { Text(m).foregroundStyle(.secondary).multilineTextAlignment(.center) }
            if let r = retry { Button("Yeniden dene", action: r).buttonStyle(.bordered).padding(.top, 4) }
        }
        .padding(32)
        .frame(maxWidth: .infinity, maxHeight: .infinity)
    }
}

/// Yükleniyor / hata / içerik: her ekranın aynı akışı.
enum Load<T> {
    case loading
    case failed(String)
    case ready(T)
}

struct LoginView: View {
    @EnvironmentObject var core: Core
    @State private var email = ""
    @State private var password = ""
    @State private var busy = false
    @State private var error: String?

    var body: some View {
        VStack(spacing: 18) {
            Image(systemName: "play.rectangle.fill").font(.system(size: 56)).foregroundStyle(Color.accent)
            Text("Stremio hesabınla gir").font(.title2.bold())
            Text("Eklentilerin, kütüphanen ve kaldığın yerler hesabından gelir.")
                .foregroundStyle(.secondary).multilineTextAlignment(.center)
            VStack(spacing: 10) {
                TextField("E-posta", text: $email)
                    .textContentType(.emailAddress).keyboardType(.emailAddress)
                    .textInputAutocapitalization(.never).autocorrectionDisabled()
                SecureField("Parola", text: $password).textContentType(.password)
                    .onSubmit(submit)
            }
            .textFieldStyle(.roundedBorder)
            if let e = error { Text(e).foregroundStyle(.red).font(.callout) }
            Button(action: submit) {
                Text(busy ? "Giriliyor…" : "Giriş yap").frame(maxWidth: .infinity)
            }
            .buttonStyle(.borderedProminent).controlSize(.large)
            .disabled(busy || email.isEmpty || password.isEmpty)
        }
        .padding(32)
        .frame(maxWidth: 420)
    }

    private func submit() {
        guard !busy else { return }
        busy = true
        error = nil
        Task {
            do { try await core.login(email: email.trimmingCharacters(in: .whitespaces), password: password) }
            catch { self.error = error.localizedDescription }
            busy = false
        }
    }
}
