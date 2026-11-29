export interface BookSource {
  source_id: number;
  torrent_id: number;
  torrent_hash: string;
  torrent_name: string;
  archive_name?: string;
  file_name?: string;
  ext: string;
  file_size: number;
  lib_id?: string;
  lib_rate: number;
  priority: number;
  peers: number;
  cached: boolean;
}

export interface BookFile {
  source_id: number;
  file_name: string;
  archive_name?: string;
  ext: string;
  size: number;
}

export interface AudioTrack {
  index: number;
  title: string;
  file_name: string;
  ext: string;
  size: number;
}

export interface Book {
  id: number;
  torrent_id: number;
  archive_name: string;
  file_name: string;
  ext: string;
  title: string;
  authors: string;
  series: string;
  series_no: number;
  genre: string;
  lang: string;
  year: number;
  file_size: number;
  lib_id: string;
  lib_rate: number;
  date: string;
  keywords: string;
  on_shelf: boolean;
  is_favorite: boolean;
  user_rating: number;
  reading_progress: number;
  review: string;
  custom_tags: string;
  created_at?: string;
  has_audio: boolean;
  sources: BookSource[];
  files: BookFile[];
  tracks?: AudioTrack[];
}

export interface ShelfItem {
  id: number;
  book_id: number;
  local_path: string;
  annotation: string;
  publisher?: string;
  city?: string;
  pub_year?: string;
  isbn?: string;
  translators?: string;
  has_cover: boolean;
  cover_url?: string;
  added_at: string;
  book: Book;
  audio_status?: string;
  audio_progress?: number;
  audio_done_bytes?: number;
  audio_total_bytes?: number;
  offline_audio: boolean;
}

export type TorrentStatus =
  | 'PENDING'
  | 'GETTING_INFO'
  | 'INDEXING'
  | 'INDEXED'
  | 'NEEDS_EXTERNAL_INPX'
  | 'ERROR';

export interface Torrent {
  id: number;
  info_hash: string;
  name: string;
  source: string;
  status: TorrentStatus;
  book_count: number;
  length: number;
  completed: number;
  progress: number;
  uploaded: number;
  downloaded: number;
  peers: number;
  seeding: boolean;
  priority: number;
  index_message: string;
  index_progress: number;
  added_at: string;
}

export interface Settings {
  cache_limit_mb: number;
  auth_enabled: boolean;
  auth_user: string;
  auth_pass: string;
  auth_local: boolean;
  auth_token?: string;
  connection_mode: string;
  remote_url: string;
  remote_user: string;
  remote_pass: string;
  listen_port: number;
  lan_ips: string[];
  app_urls: string[];
  opds_urls: string[];
  db_bytes: number;
  cache_bytes: number;
  shelf_bytes: number;
  opds_only: boolean;
}

export interface CatalogFacet {
  name: string;
  count: number;
}

export interface CatalogData {
  authors: CatalogFacet[];
  series: CatalogFacet[];
  genres: CatalogFacet[];
  langs: CatalogFacet[];
  exts: CatalogFacet[];
}

export interface BookListResponse {
  books: Book[];
  total: number;
  page: number;
  page_size: number;
}

export interface ShelfResponse {
  items: ShelfItem[];
}

export interface TorrentsResponse {
  torrents: Torrent[];
  cache_bytes: number;
  db_bytes: number;
}

export interface SearchPreset {
  id: number;
  name: string;
  query: string;
  filters: string;
}

export interface AudioStatus {
  book_id: number;
  status: 'absent' | 'queued' | 'downloading' | 'ready' | 'error' | string;
  progress: number;
  done_bytes: number;
  total_bytes: number;
  current_track: number;
  total_tracks: number;
  error?: string;
}

export interface FavoriteAuthor {
  author_name: string;
  book_count?: number;
}

export interface SearchState {
  q: string;
  author: string;
  series: string;
  genre: string;
  lang: string;
  torrentHash: string;
  contentType: 'all' | 'text' | 'audio';
  sort: string;
  favorite: boolean;
  page: number;
  pageSize: number;
}

export type Section = 'catalog' | 'shelf' | 'torrents' | 'mcp' | 'settings';
export type CatalogView = 'search' | 'favorites' | 'authors';
