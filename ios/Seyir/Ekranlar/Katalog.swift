import SwiftUI

/// Afiş kartı: katalog satırlarında ve ızgaralarda.
struct PosterCard: View {
    let item: MetaPreview
    var width: CGFloat = 140
    var progress: Double? = nil

    var body: some View {
        VStack(alignment: .leading, spacing: 6) {
            ZStack(alignment: .bottom) {
                AsyncImage(url: URL(string: item.poster ?? "")) { phase in
                    switch phase {
                    case .success(let img): img.resizable().scaledToFill()
                    default:
                        ZStack {
                            Color.card
                            Text(item.name).font(.caption).foregroundStyle(.secondary).multilineTextAlignment(.center).padding(6)
                        }
                    }
                }
                .frame(width: width, height: width * 1.5)
                .clipped()
                if let p = progress, p > 0 {
                    GeometryReader { g in
                        ZStack(alignment: .leading) {
                            Rectangle().fill(.black.opacity(0.6))
                            Rectangle().fill(Color.accent).frame(width: g.size.width * p)
                        }
                    }
                    .frame(height: 4)
                }
            }
            .clipShape(RoundedRectangle(cornerRadius: 10))
            Text(item.name).font(.subheadline).lineLimit(1).frame(width: width, alignment: .leading)
        }
    }
}

struct HomeView: View {
    @EnvironmentObject var core: Core
    @State private var state: Load<[Row]> = .loading
    @State private var resume: [LibItem] = []

    var body: some View {
        Group {
            switch state {
            case .loading: ProgressView("Kataloglar yükleniyor…")
            case .failed(let e): ContentUnavailable(title: "Kataloglar alınamadı", message: e, systemImage: "wifi.exclamationmark") { Task { await load(refresh: true) } }
            case .ready(let rows):
                ScrollView {
                    LazyVStack(alignment: .leading, spacing: 26) {
                        if !resume.isEmpty {
                            Shelf(title: "İzlemeye devam et", subtitle: nil) {
                                ForEach(resume) { it in
                                    NavigationLink(value: it.preview) { PosterCard(item: it.preview, progress: it.progress) }
                                }
                            }
                        }
                        ForEach(rows) { row in
                            Shelf(title: row.name, subtitle: "\(row.addon) · \(typeName(row.type))", more: row) {
                                ForEach(row.items) { m in
                                    NavigationLink(value: m) { PosterCard(item: m) }
                                }
                            }
                        }
                    }
                    .padding(.vertical)
                }
                .refreshable { await load(refresh: true) }
            }
        }
        .navigationTitle("Ana sayfa")
        .navigationDestination(for: MetaPreview.self) { DetailView(item: $0) }
        .navigationDestination(for: Row.self) { CatalogGrid(row: $0) }
        .task { if case .loading = state { await load(refresh: false) } }
    }

    private func load(refresh: Bool) async {
        do {
            async let rows: [Row] = core.get("/api/home", refresh ? ["refresh": "1"] : [:])
            async let lib: Library? = try? core.get("/api/library")
            let (r, l) = try await (rows, lib)
            resume = l?.resume ?? []
            state = .ready(r)
        } catch {
            state = .failed(error.localizedDescription)
        }
    }
}

/// Yatay kayan satır.
struct Shelf<Content: View>: View {
    let title: String
    let subtitle: String?
    var more: Row? = nil
    @ViewBuilder let content: () -> Content

    var body: some View {
        VStack(alignment: .leading, spacing: 10) {
            HStack(alignment: .firstTextBaseline) {
                Text(title).font(.title3.bold())
                if let s = subtitle { Text(s).font(.caption).foregroundStyle(.secondary) }
                Spacer()
                if let r = more { NavigationLink("Tümü", value: r).font(.callout) }
            }
            .padding(.horizontal)
            ScrollView(.horizontal, showsIndicators: false) {
                LazyHStack(alignment: .top, spacing: 14) { content() }
                    .padding(.horizontal)
            }
            .buttonStyle(.plain)
        }
    }
}

func typeName(_ t: String) -> String {
    switch t {
    case "movie": return "Film"
    case "series": return "Dizi"
    case "anime": return "Anime"
    case "channel": return "Kanal"
    case "tv": return "TV"
    default: return t
    }
}

/// Bir kataloğun tamamı: kaydırdıkça sonraki sayfa, tür süzgeci.
struct CatalogGrid: View {
    let row: Row
    @EnvironmentObject var core: Core
    @State private var items: [MetaPreview] = []
    @State private var genre: String? = nil
    @State private var done = false
    @State private var busy = false

    var body: some View {
        ScrollView {
            LazyVGrid(columns: [GridItem(.adaptive(minimum: 140), spacing: 16)], spacing: 20) {
                ForEach(items) { m in
                    NavigationLink(value: m) { PosterCard(item: m) }
                        .onAppear { if m == items.last { Task { await more() } } }
                }
            }
            .padding()
            .buttonStyle(.plain)
            if busy { ProgressView().padding() }
        }
        .navigationTitle(row.name)
        .toolbar {
            if let g = row.genres, !g.isEmpty {
                Menu {
                    Button("Hepsi") { setGenre(nil) }
                    ForEach(g, id: \.self) { x in Button(x) { setGenre(x) } }
                } label: { Label(genre ?? "Tür", systemImage: "line.3.horizontal.decrease.circle") }
            }
        }
        .task { if items.isEmpty { items = row.items; await more() } }
    }

    private func setGenre(_ g: String?) {
        genre = g
        items = []
        done = false
        Task { await more() }
    }

    private func more() async {
        guard !busy, !done else { return }
        busy = true
        defer { busy = false }
        var q = ["addon": row.addonId, "type": row.type, "id": row.id, "skip": String(items.count)]
        if let g = genre { q["genre"] = g }
        let next: [MetaPreview] = (try? await core.get("/api/catalog", q)) ?? []
        let known = Set(items.map(\.id))
        let fresh = next.filter { !known.contains($0.id) }
        if fresh.isEmpty { done = true }
        items += fresh
    }
}

struct SearchView: View {
    @EnvironmentObject var core: Core
    @State private var query = ""
    @State private var state: Load<[Row]>? = nil

    var body: some View {
        Group {
            switch state {
            case nil: ContentUnavailable(title: "Film ya da dizi ara", message: "Arama, kurulu eklentilerinin hepsinde yapılır.", systemImage: "magnifyingglass")
            case .loading: ProgressView("Aranıyor…")
            case .failed(let e): ContentUnavailable(title: "Arama yapılamadı", message: e)
            case .ready(let rows) where rows.isEmpty: ContentUnavailable(title: "Sonuç yok", message: "“\(query)” için bir şey bulunamadı.")
            case .ready(let rows):
                ScrollView {
                    LazyVStack(alignment: .leading, spacing: 26) {
                        ForEach(rows) { row in
                            Shelf(title: row.name, subtitle: "\(row.addon) · \(typeName(row.type))") {
                                ForEach(row.items) { m in NavigationLink(value: m) { PosterCard(item: m) } }
                            }
                        }
                    }
                    .padding(.vertical)
                }
            }
        }
        .navigationTitle("Ara")
        .navigationDestination(for: MetaPreview.self) { DetailView(item: $0) }
        .searchable(text: $query, placement: .navigationBarDrawer(displayMode: .always), prompt: "Film, dizi, oyuncu…")
        .onSubmit(of: .search) { Task { await search() } }
    }

    private func search() async {
        let q = query.trimmingCharacters(in: .whitespaces)
        guard !q.isEmpty else { return }
        state = .loading
        do { state = .ready(try await core.get("/api/search", ["q": q])) }
        catch { state = .failed(error.localizedDescription) }
    }
}

struct LibraryView: View {
    @EnvironmentObject var core: Core
    @State private var state: Load<Library> = .loading

    var body: some View {
        Group {
            switch state {
            case .loading: ProgressView()
            case .failed(let e): ContentUnavailable(title: "Kütüphane alınamadı", message: e) { Task { await load() } }
            case .ready(let lib) where lib.library.isEmpty && lib.resume.isEmpty:
                ContentUnavailable(title: "Kütüphane boş", message: "Bir içeriğin sayfasında “Kütüphaneye ekle” de.", systemImage: "books.vertical")
            case .ready(let lib):
                ScrollView {
                    VStack(alignment: .leading, spacing: 26) {
                        if !lib.resume.isEmpty {
                            Shelf(title: "İzlemeye devam et", subtitle: nil) {
                                ForEach(lib.resume) { it in NavigationLink(value: it.preview) { PosterCard(item: it.preview, progress: it.progress) } }
                            }
                        }
                        if !lib.library.isEmpty {
                            Text("Kütüphane").font(.title3.bold()).padding(.horizontal)
                            LazyVGrid(columns: [GridItem(.adaptive(minimum: 140), spacing: 16)], spacing: 20) {
                                ForEach(lib.library) { it in NavigationLink(value: it.preview) { PosterCard(item: it.preview, progress: it.progress) } }
                            }
                            .padding(.horizontal)
                            .buttonStyle(.plain)
                        }
                    }
                    .padding(.vertical)
                }
                .refreshable { await load() }
            }
        }
        .navigationTitle("Kütüphane")
        .navigationDestination(for: MetaPreview.self) { DetailView(item: $0) }
        .task { await load() }
    }

    private func load() async {
        do { state = .ready(try await core.get("/api/library")) }
        catch { state = .failed(error.localizedDescription) }
    }
}
