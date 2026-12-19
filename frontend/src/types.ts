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
  edition_id?: number;
  priority: number;
  peers: number;
  cached: boolean;
}

export interface Edition {
  id: number;
  book_id: number;
  series_id: number;
  series: string;
  series_no: number;
  lang: string;
  title: string;
  legacy: boolean;
  source_count: number;
  preferred_source_id: number;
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
  primary_series?: string;
  primary_series_no?: number;
  translation?: 'exact' | 'primary' | 'unverified' | 'missing';
  series_count?: number;
  editions?: Edition[];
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
  cover_version?: number;
  added_at: string;
  book: Book;
  search_snippet?: string;
  search_field?: string;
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
  parent_id?: number;
  branch_books?: number;
  branch_size?: number;
  children?: Torrent[];
}

export interface TorrentUpdatePreview {
  old_coverage: number;
  new_coverage: number;
  absorbed_children: string[];
  recommendation: 'replace' | 'attach' | 'ambiguous';
  old_files: Array<{path: string; size: number}>;
  new_files: Array<{path: string; size: number}>;
  added_files: Array<{path: string; size: number}>;
  added_bytes: number;
}

export interface TorrentUpdateApply {
  ok: boolean;
  action?: string;
  old_info_hash?: string;
  info_hash?: string;
  reindexed?: boolean;
  books?: number;
  deleted_children?: number;
}

export interface AppVersion {
  version: string;
  display: string;
  commit: string;
  build_date: string;
  channel: string;
  platform: string;
}

export interface UpdateAsset {
  url: string;
  size: number;
  sha256: string;
  version_code?: number;
}

export interface UpdateCheck {
  current_version: string;
  current_channel: string;
  latest_version?: string;
  latest_channel?: string;
  released_at?: string;
  notes?: string;
  platform: string;
  available: boolean;
  mandatory?: boolean;
  asset?: UpdateAsset;
  checked_at?: string;
  error?: string;
}

export interface UpdateDownload {
  status: 'idle' | 'downloading' | 'ready' | 'error' | string;
  version?: string;
  done_bytes?: number;
  total_bytes?: number;
  path?: string;
  sha256?: string;
  error?: string;
  updated_at?: string;
}

export interface UpdateStatusResponse {
  check: UpdateCheck;
  download: UpdateDownload;
}

export interface Settings {
  cache_limit_mb: number;
  stream_cache_mode: 'ram' | 'disk' | string;
  stream_ram_bytes: number;
  stream_ram_limit_bytes: number;
  stream_ram_limit_min_mb: number;
  stream_ram_limit_max_mb: number;
  auth_enabled: boolean;
  auth_user: string;
  auth_pass: string;
  auth_local: boolean;
  auth_token?: string;
  connection_mode: string;
  remote_url: string;
  remote_user: string;
  remote_pass: string;
  host_mode: boolean;
  instance_id: string;
  connected_clients: number;
  listen_port: number;
  lan_ips: string[];
  app_urls: string[];
  opds_urls: string[];
  db_bytes: number;
  cache_bytes: number;
  shelf_bytes: number;
  covers_bytes: number;
  data_bytes: number;
  books_dir: string;
  covers_dir: string;
  default_books_dir: string;
  default_covers_dir: string;
  disk_free_bytes: number;
  disk_total_bytes: number;
  torrent_bt_port: number;
  torrent_bt_upnp: boolean;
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

export interface Collection {
  id: number;
  kind: string;
  name: string;
  author: string;
  count: number;
  matched: number;
  lang: string;
  year_min: number;
  year_max: number;
  distinct_authors?: number;
  cover_book_ids: number[];
}

export interface CollectionListResponse {
  collections: Collection[];
}

export interface CollectionBooksResponse extends BookListResponse {
  collection: Collection;
}

export interface CollectionFetchJob {
  job_id: string;
  collection_id: number;
  status: 'running' | 'done' | 'cancelled' | 'error' | string;
  total: number;
  done: number;
  added: number;
  skipped: number;
  ambiguous?: number;
  failed: number;
  current_book_id?: number;
  current_title?: string;
  error?: string;
}

export interface CollectionFetchItem {
  book_id: number;
  edition_id: number;
  allow_unverified?: boolean;
}

export interface CollectionFetchStart {
  job_id: string;
  total: number;
  shelf_collection_id?: number;
  shelf_collection_created?: boolean;
}

export interface LiveLibUnmatchedItem {
  title: string;
  author: string;
}

export interface LiveLibImportPreview {
  import_id: string;
  file_name: string;
  total_rows: number;
  unique: number;
  duplicates: number;
  matched: number;
  unmatched: number;
  total_bytes: number;
  avg_bytes: number;
  ambiguous: number;
  on_shelf: number;
  downloadable: number;
  unmatched_items?: LiveLibUnmatchedItem[];
}

export interface ShelfResponse {
  items: ShelfItem[];
  query?: string;
}

export interface ShelfCollectionRules {
  author?: string;
  genre?: string;
  series?: string;
  year_from?: number;
  year_to?: number;
  favorite?: boolean;
  min_rating?: number;
}

export interface ShelfCollection {
  id: number;
  name: string;
  kind: 'static' | 'smart' | string;
  rules: string;
  book_ids: number[];
  created_at?: string;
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
  year: number;
  minRate: number;
  ext: string;
  page: number;
  pageSize: number;
}

export type Section = 'catalog' | 'shelf' | 'torrents' | 'mcp' | 'settings';
export type CatalogView = 'search' | 'favorites' | 'authors';
