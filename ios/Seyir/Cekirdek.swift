import Foundation
import Security
import Cekirdek

/// Uygulamanın içindeki Go çekirdeğine (yerel HTTP API) bağlanır. Stremio hesabının anahtarı Keychain'de durur.
@MainActor
final class Core: ObservableObject {
    static let shared = Core()

    let base: String
    let startError: String?
    @Published var authKey: String? {
        didSet { Keychain.write(authKey) }
    }
    @Published var email: String? {
        didSet { UserDefaults.standard.set(email, forKey: "email") }
    }

    private init() {
        let dir = FileManager.default.urls(for: .cachesDirectory, in: .userDomainMask)[0]
            .appendingPathComponent("seyir", isDirectory: true)
        try? FileManager.default.createDirectory(at: dir, withIntermediateDirectories: true)
        var err: NSError?
        base = MobilBaslat(dir.path, &err)
        startError = err?.localizedDescription
        authKey = Keychain.read()
        email = UserDefaults.standard.string(forKey: "email")
    }

    // MARK: - istekler

    private static let decoder = JSONDecoder()

    func get<T: Decodable>(_ path: String, _ query: [String: String] = [:]) async throws -> T {
        var c = URLComponents(string: base + path)!
        if !query.isEmpty {
            c.queryItems = query.sorted { $0.key < $1.key }.map { URLQueryItem(name: $0.key, value: $0.value) }
        }
        return try await send(URLRequest(url: c.url!))
    }

    func post<T: Decodable, B: Encodable>(_ path: String, _ body: B, method: String = "POST") async throws -> T {
        var r = URLRequest(url: URL(string: base + path)!)
        r.httpMethod = method
        r.setValue("application/json", forHTTPHeaderField: "content-type")
        r.httpBody = try JSONEncoder().encode(body)
        return try await send(r)
    }

    private func send<T: Decodable>(_ req: URLRequest) async throws -> T {
        var req = req
        req.timeoutInterval = 60
        if let k = authKey { req.setValue(k, forHTTPHeaderField: "x-auth-key") }
        let (data, res) = try await URLSession.shared.data(for: req)
        let code = (res as? HTTPURLResponse)?.statusCode ?? 0
        if code >= 400 {
            let msg = (try? Core.decoder.decode([String: String].self, from: data))?["error"] ?? "Hata \(code)"
            if code == 401 && req.url?.path.hasSuffix("/api/login") == false { authKey = nil }
            throw CoreError(message: msg)
        }
        return try Core.decoder.decode(T.self, from: data)
    }

    // MARK: - hesap

    func login(email: String, password: String) async throws {
        struct Body: Encodable { let email: String; let password: String }
        let s: Session = try await post("/api/login", Body(email: email, password: password))
        self.email = s.user?.email ?? email
        authKey = s.authKey
    }

    func logout() async {
        struct Ok: Decodable {}
        _ = try? await post("/api/logout", [String: String]()) as Ok
        authKey = nil
    }
}

struct CoreError: LocalizedError {
    let message: String
    var errorDescription: String? { message }
}

/// Stremio oturum anahtarı için en küçük Keychain sarmalayıcısı.
enum Keychain {
    private static let query: [String: Any] = [
        kSecClass as String: kSecClassGenericPassword,
        kSecAttrService as String: "seyir",
        kSecAttrAccount as String: "stremio-authKey",
    ]

    static func read() -> String? {
        var q = query
        q[kSecReturnData as String] = true
        var out: AnyObject?
        guard SecItemCopyMatching(q as CFDictionary, &out) == errSecSuccess, let d = out as? Data else { return nil }
        return String(data: d, encoding: .utf8)
    }

    static func write(_ value: String?) {
        SecItemDelete(query as CFDictionary)
        guard let v = value else { return }
        var q = query
        q[kSecValueData as String] = Data(v.utf8)
        q[kSecAttrAccessible as String] = kSecAttrAccessibleAfterFirstUnlock
        SecItemAdd(q as CFDictionary, nil)
    }
}
