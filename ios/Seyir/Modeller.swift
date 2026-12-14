import Foundation

// Go çekirdeğinin JSON'u (cekirdek/sunucu, cekirdek/stremio) ile birebir.

struct Session: Decodable {
    struct User: Decodable { let email: String? }
    let authKey: String
    let user: User?
}

struct MetaPreview: Decodable, Identifiable, Hashable {
    let id: String
    let type: String
    let name: String
    let poster: String?
    let posterShape: String?
    let background: String?
    let logo: String?
    let description: String?
    let releaseInfo: String?
    let imdbRating: String?
    let genres: [String]?
}

struct Meta: Decodable {
    let id: String
    let type: String
    let name: String
    let poster: String?
    let background: String?
    let logo: String?
    let description: String?
    let releaseInfo: String?
    let imdbRating: String?
    let genres: [String]?
    let runtime: String?
    let videos: [Video]?

    var preview: MetaPreview {
        MetaPreview(id: id, type: type, name: name, poster: poster, posterShape: nil, background: background, logo: logo,
                    description: description, releaseInfo: releaseInfo, imdbRating: imdbRating, genres: genres)
    }
}

struct Video: Decodable, Identifiable, Hashable {
    let id: String
    let title: String?
    let season: Int?
    let episode: Int?
    let released: String?
    let thumbnail: String?
    let overview: String?

    var label: String {
        let t = (title?.isEmpty == false) ? title! : "Bölüm \(episode ?? 0)"
        if let e = episode, e > 0 { return "\(e). \(t)" }
        return t
    }
}

struct Row: Decodable, Identifiable {
    let addon: String
    let addonId: String
    let type: String
    let id: String
    let name: String
    let genres: [String]?
    let items: [MetaPreview]
    var key: String { "\(addonId)/\(type)/\(id)" }
}

extension Row: Hashable {
    static func == (a: Row, b: Row) -> Bool { a.key == b.key }
    func hash(into h: inout Hasher) { h.combine(key) }
}

struct Subtitle: Decodable, Hashable {
    let id: String?
    let url: String
    let lang: String
}

struct PlayStream: Decodable, Identifiable, Hashable {
    let name: String?
    let title: String?
    let description: String?
    let infoHash: String?
    let fileIdx: Int?
    let url: String?
    let addon: String
    let playUrl: String?
    let subtitles: [Subtitle]?

    var id: String { (playUrl ?? "") + (title ?? "") + (name ?? "") }
    /// Eklentinin satırları: ilki çoğunlukla dosya adı, kalanı boyut/eş bilgisi.
    var lines: [String] {
        (title ?? description ?? "").split(separator: "\n").map(String.init).filter { !$0.isEmpty }
    }
    var badge: String { (name ?? addon).replacingOccurrences(of: "\n", with: " ") }
    var isTorrent: Bool { infoHash != nil }
}

struct StreamGroup: Decodable, Identifiable {
    let addon: String
    let error: String?
    let streams: [PlayStream]
    var id: String { addon }
}

struct LibItem: Decodable, Identifiable, Hashable {
    let id: String
    let type: String
    let name: String
    let poster: String?
    let videoId: String?
    let timeOffset: Int
    let duration: Int
    let lastWatched: String?
    let inLibrary: Bool

    var progress: Double { duration > 0 ? min(1, Double(timeOffset) / Double(duration)) : 0 }
    var preview: MetaPreview {
        MetaPreview(id: id, type: type, name: name, poster: poster, posterShape: nil, background: nil, logo: nil,
                    description: nil, releaseInfo: nil, imdbRating: nil, genres: nil)
    }
}

struct Library: Decodable {
    let resume: [LibItem]
    let library: [LibItem]
    enum CodingKeys: String, CodingKey { case resume = "continue", library }
}

struct EngineSettings: Codable, Equatable {
    var uploadKbps: Int
    var cacheMB: Int
}

struct EngineStat: Decodable {
    let hash: String
    let name: String?
    let peers: Int
    let seeders: Int
    let known: Int?
    let downBps: Double
    let upBps: Double
    let completed: Int64
    let length: Int64
}

struct Empty: Decodable {}

/// Oynatıcıya ne açılacağı: kaynak + hangi içerik/bölüm (ilerlemeyi hesaba yazmak için).
struct PlayRequest: Identifiable {
    let stream: PlayStream
    let meta: MetaPreview
    let videoId: String
    let title: String
    let startMs: Int
    let subtitles: [Subtitle]
    var id: String { stream.id + videoId }
}

func mbps(_ bps: Double) -> String {
    bps >= 1_000_000 ? String(format: "%.1f Mbit/s", bps / 1_000_000) : String(format: "%.0f kbit/s", bps / 1000)
}

func clock(_ ms: Int) -> String {
    let s = max(0, ms / 1000)
    return s >= 3600 ? String(format: "%d:%02d:%02d", s / 3600, s / 60 % 60, s % 60) : String(format: "%d:%02d", s / 60, s % 60)
}
