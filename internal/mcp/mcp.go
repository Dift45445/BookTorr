// Package mcp exposes a small read-only Model Context Protocol server over
// stdio and HTTP SSE.
package mcp

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"strings"
	"sync"

	"booktorr/internal/booktext"
	"booktorr/internal/db"
	"booktorr/internal/extractor"
	"booktorr/internal/torrent"
)

const protocolVersion = "2024-11-05"

type Server struct {
	DB      *db.DB
	Mgr     *torrent.Manager
	Shelf   *extractor.Service
	Version string

	sessionsMu sync.Mutex
	sessions   map[string]*sseSession
}

func New(database *db.DB, mgr *torrent.Manager, shelf *extractor.Service) *Server {
	return &Server{
		DB: database, Mgr: mgr, Shelf: shelf, Version: "1.6.0",
		sessions: make(map[string]*sseSession),
	}
}

type rpcRequest struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id"`
	Method  string          `json:"method"`
	Params  json.RawMessage `json:"params"`
}

type rpcResponse struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id,omitempty"`
	Result  any             `json:"result,omitempty"`
	Error   *rpcError       `json:"error,omitempty"`
}

type rpcError struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
}

type toolCallParams struct {
	Name      string          `json:"name"`
	Arguments json.RawMessage `json:"arguments"`
}

type toolContent struct {
	Type string `json:"type"`
	Text string `json:"text"`
}

type toolResult struct {
	Content []toolContent `json:"content"`
	IsError bool          `json:"isError,omitempty"`
}

// Handle processes one JSON-RPC message. It returns nil for notifications.
func (s *Server) Handle(ctx context.Context, raw []byte) []byte {
	var req rpcRequest
	if err := json.Unmarshal(raw, &req); err != nil {
		return marshalResponse(rpcResponse{
			JSONRPC: "2.0",
			Error:   &rpcError{Code: -32700, Message: "parse error"},
		})
	}
	if len(req.ID) == 0 {
		// Notifications do not receive a response.
		return nil
	}
	result, rpcErr := s.dispatch(ctx, req.Method, req.Params)
	resp := rpcResponse{JSONRPC: "2.0", ID: req.ID}
	if rpcErr != nil {
		resp.Error = rpcErr
	} else {
		resp.Result = result
	}
	return marshalResponse(resp)
}

func marshalResponse(resp rpcResponse) []byte {
	data, err := json.Marshal(resp)
	if err != nil {
		data, _ = json.Marshal(rpcResponse{
			JSONRPC: "2.0",
			Error:   &rpcError{Code: -32603, Message: err.Error()},
		})
	}
	return data
}

func (s *Server) dispatch(ctx context.Context, method string, params json.RawMessage) (any, *rpcError) {
	switch method {
	case "initialize":
		return map[string]any{
			"protocolVersion": protocolVersion,
			"capabilities": map[string]any{
				"tools": map[string]any{},
			},
			"serverInfo": map[string]any{
				"name":    "booktorr",
				"version": s.Version,
			},
		}, nil
	case "ping":
		return map[string]any{}, nil
	case "tools/list":
		return map[string]any{"tools": toolDefinitions()}, nil
	case "tools/call":
		return s.callTool(ctx, params)
	default:
		return nil, &rpcError{Code: -32601, Message: "method not found: " + method}
	}
}

func (s *Server) callTool(ctx context.Context, raw json.RawMessage) (any, *rpcError) {
	var call toolCallParams
	if len(raw) > 0 {
		if err := json.Unmarshal(raw, &call); err != nil {
			return nil, &rpcError{Code: -32602, Message: "invalid tool call: " + err.Error()}
		}
	}
	if call.Name == "" {
		return nil, &rpcError{Code: -32602, Message: "tool name is required"}
	}
	var (
		value any
		err   error
	)
	switch call.Name {
	case "search_books":
		value, err = s.searchBooks(ctx, call.Arguments)
	case "browse_catalog":
		value, err = s.browseCatalog(ctx, call.Arguments)
	case "get_book_metadata":
		value, err = s.getBookMetadata(ctx, call.Arguments)
	case "get_book_toc":
		value, err = s.getBookTOC(ctx, call.Arguments)
	case "read_book_chapter":
		value, err = s.readBookChapter(ctx, call.Arguments)
	default:
		return nil, &rpcError{Code: -32602, Message: "unknown tool: " + call.Name}
	}
	if err != nil {
		return toolResult{
			Content: []toolContent{{Type: "text", Text: err.Error()}},
			IsError: true,
		}, nil
	}
	text, err := json.Marshal(value)
	if err != nil {
		return nil, &rpcError{Code: -32603, Message: err.Error()}
	}
	return toolResult{Content: []toolContent{{Type: "text", Text: string(text)}}}, nil
}

func (s *Server) searchBooks(_ context.Context, raw json.RawMessage) (any, error) {
	var args struct {
		Query       string `json:"query"`
		Author      string `json:"author"`
		Title       string `json:"title"`
		Series      string `json:"series"`
		Genre       string `json:"genre"`
		Lang        string `json:"lang"`
		Ext         string `json:"ext"`
		Year        int    `json:"year"`
		MinRate     int    `json:"min_rate"`
		TorrentHash string `json:"torrent_hash"`
		ContentType string `json:"content_type"`
		Sort        string `json:"sort"`
		Limit       int    `json:"limit"`
		Page        int    `json:"page"`
	}
	if len(raw) > 0 {
		if err := json.Unmarshal(raw, &args); err != nil {
			return nil, err
		}
	}
	if args.Limit <= 0 {
		args.Limit = 20
	}
	if args.Limit > 100 {
		args.Limit = 100
	}
	if args.Series != "" && args.Sort == "" {
		args.Sort = "series_asc"
	}
	books, total, err := s.DB.SearchBooksAdvanced(db.SearchParams{
		Query: args.Query, Author: args.Author, Title: args.Title,
		Series: args.Series, Genre: args.Genre, Lang: args.Lang, Ext: args.Ext,
		Year: args.Year, MinRate: args.MinRate, Page: args.Page, PageSize: args.Limit,
		TorrentHash: args.TorrentHash, ContentType: args.ContentType, Sort: args.Sort,
	})
	if err != nil {
		return nil, err
	}
	out := make([]map[string]any, 0, len(books))
	for _, b := range books {
		out = append(out, bookMap(b))
	}
	page := args.Page
	if page < 1 {
		page = 1
	}
	return map[string]any{
		"books":     out,
		"total":     total,
		"page":      page,
		"page_size": args.Limit,
	}, nil
}

func (s *Server) browseCatalog(_ context.Context, raw json.RawMessage) (any, error) {
	var args struct {
		TorrentHash string `json:"torrent_hash"`
		Section     string `json:"section"`
		Prefix      string `json:"prefix"`
		Query       string `json:"query"`
		Limit       int    `json:"limit"`
	}
	if len(raw) > 0 {
		if err := json.Unmarshal(raw, &args); err != nil {
			return nil, err
		}
	}
	if args.Limit <= 0 {
		args.Limit = 50
	}
	if args.Limit > 500 {
		args.Limit = 500
	}
	section := strings.ToLower(strings.TrimSpace(args.Section))
	if section == "" {
		section = "torrents"
	}
	if section == "torrents" {
		items := make([]map[string]any, 0)
		if s.Mgr != nil {
			hash := strings.ToLower(strings.TrimSpace(args.TorrentHash))
			needle := strings.ToLower(strings.TrimSpace(args.Query))
			for _, info := range s.Mgr.List() {
				if hash != "" && !strings.EqualFold(info.InfoHash, hash) {
					continue
				}
				if needle != "" && !strings.Contains(strings.ToLower(info.Name), needle) &&
					!strings.Contains(strings.ToLower(info.InfoHash), needle) {
					continue
				}
				items = append(items, map[string]any{
					"info_hash":  info.InfoHash,
					"name":       info.Name,
					"status":     info.Status,
					"book_count": info.BookCount,
					"priority":   info.Priority,
				})
				if len(items) >= args.Limit {
					break
				}
			}
		}
		return map[string]any{
			"torrent": strings.ToLower(strings.TrimSpace(args.TorrentHash)),
			"section": section,
			"items":   items,
		}, nil
	}

	items, err := s.DB.CatalogSection(args.TorrentHash, section, args.Prefix, args.Query, args.Limit)
	if err != nil {
		return nil, err
	}
	if items == nil {
		items = []db.CatalogFacet{}
	}
	return map[string]any{
		"torrent": strings.ToLower(strings.TrimSpace(args.TorrentHash)),
		"section": section,
		"items":   items,
	}, nil
}

func (s *Server) getBookMetadata(ctx context.Context, raw json.RawMessage) (any, error) {
	id, err := bookIDArg(raw)
	if err != nil {
		return nil, err
	}
	item, err := s.Shelf.Fetch(ctx, id)
	if err != nil {
		return nil, err
	}
	book, err := s.DB.GetBook(id)
	if err != nil {
		return nil, err
	}
	return map[string]any{
		"book":        bookMap(*book),
		"annotation":  item.Annotation,
		"publisher":   item.Publisher,
		"city":        item.City,
		"pub_year":    item.PubYear,
		"isbn":        item.ISBN,
		"translators": item.Translators,
		"local_path":  item.LocalPath,
		"has_cover":   item.HasCover,
	}, nil
}

func (s *Server) getBookTOC(ctx context.Context, raw json.RawMessage) (any, error) {
	id, err := bookIDArg(raw)
	if err != nil {
		return nil, err
	}
	item, err := s.Shelf.Fetch(ctx, id)
	if err != nil {
		return nil, err
	}
	if extractor.IsDownloadOnlyExt(item.Book.Ext) {
		return nil, fmt.Errorf("формат %s не поддерживает чтение глав: только скачивание или открытие во внешнем приложении", strings.ToLower(strings.TrimPrefix(item.Book.Ext, ".")))
	}
	chapters, err := booktext.ParseFile(item.LocalPath, item.Book.Ext)
	if err != nil {
		return nil, err
	}
	out := make([]map[string]any, 0, len(chapters))
	for _, ch := range chapters {
		out = append(out, map[string]any{"index": ch.Index, "title": ch.Title})
	}
	return map[string]any{"book_id": id, "chapters": out}, nil
}

func (s *Server) readBookChapter(ctx context.Context, raw json.RawMessage) (any, error) {
	var args struct {
		BookID  int64  `json:"book_id"`
		Chapter int    `json:"chapter"`
		Title   string `json:"title"`
	}
	if len(raw) > 0 {
		if err := json.Unmarshal(raw, &args); err != nil {
			return nil, err
		}
	}
	if args.BookID == 0 {
		return nil, fmt.Errorf("book_id is required")
	}
	item, err := s.Shelf.Fetch(ctx, args.BookID)
	if err != nil {
		return nil, err
	}
	if extractor.IsDownloadOnlyExt(item.Book.Ext) {
		return nil, fmt.Errorf("формат %s не поддерживает чтение глав: только скачивание или открытие во внешнем приложении", strings.ToLower(strings.TrimPrefix(item.Book.Ext, ".")))
	}
	chapters, err := booktext.ParseFile(item.LocalPath, item.Book.Ext)
	if err != nil {
		return nil, err
	}
	var selected *booktext.Chapter
	for i := range chapters {
		if args.Title != "" && strings.EqualFold(chapters[i].Title, args.Title) {
			selected = &chapters[i]
			break
		}
		if args.Title == "" && chapters[i].Index == args.Chapter {
			selected = &chapters[i]
			break
		}
	}
	if selected == nil {
		if args.Title != "" {
			return nil, fmt.Errorf("chapter %q not found", args.Title)
		}
		return nil, fmt.Errorf("chapter %d not found", args.Chapter)
	}
	return map[string]any{
		"book_id": args.BookID,
		"index":   selected.Index,
		"title":   selected.Title,
		"text":    selected.Text,
	}, nil
}

func bookIDArg(raw json.RawMessage) (int64, error) {
	var args struct {
		BookID int64 `json:"book_id"`
	}
	if len(raw) > 0 {
		if err := json.Unmarshal(raw, &args); err != nil {
			return 0, err
		}
	}
	if args.BookID == 0 {
		return 0, fmt.Errorf("book_id is required")
	}
	return args.BookID, nil
}

func bookMap(b db.Book) map[string]any {
	sources := make([]map[string]any, 0, len(b.Sources))
	for _, src := range b.Sources {
		sources = append(sources, map[string]any{
			"source_id":    src.ID,
			"torrent_name": src.TorrentName,
			"archive_name": src.ArchiveName,
			"file_name":    src.FileName,
			"ext":          src.Ext,
			"file_size":    src.FileSize,
			"lib_rate":     src.LibRate,
			"priority":     src.Priority,
		})
	}
	formats := make([]map[string]any, 0, len(b.Sources))
	seen := map[string]bool{}
	for _, src := range b.Sources {
		ext := strings.ToLower(strings.TrimPrefix(strings.TrimSpace(src.Ext), "."))
		if mcpAudioExt(ext) {
			ext = "audio"
		}
		if seen[ext] {
			continue
		}
		seen[ext] = true
		formats = append(formats, map[string]any{
			"source_id":    src.ID,
			"ext":          ext,
			"size":         src.FileSize,
			"torrent_hash": src.TorrentHash,
		})
	}
	return map[string]any{
		"id":          b.ID,
		"title":       b.Title,
		"authors":     b.Authors,
		"series":      b.Series,
		"series_no":   b.SeriesNo,
		"genre":       b.Genre,
		"lang":        b.Lang,
		"year":        b.Year,
		"ext":         b.Ext,
		"file_size":   b.FileSize,
		"lib_rate":    b.LibRate,
		"is_favorite": b.IsFavorite,
		"user_rating": b.UserRating,
		"sources":     sources,
		"formats":     formats,
	}
}

// mcpAudioExt mirrors api.isAudioBookExt so the MCP package stays independent
// of the api package.
func mcpAudioExt(ext string) bool {
	switch strings.ToLower(strings.TrimPrefix(ext, ".")) {
	case "mp3", "m4b", "m4a", "ogg", "opus", "flac":
		return true
	}
	return false
}

func toolDefinitions() []map[string]any {
	return []map[string]any{
		{
			"name":        "search_books",
			"description": "Search the BookTorr catalog. Returns unique book cards with available sources.",
			"inputSchema": map[string]any{
				"type": "object",
				"properties": map[string]any{
					"query":        map[string]any{"type": "string"},
					"author":       map[string]any{"type": "string"},
					"title":        map[string]any{"type": "string"},
					"series":       map[string]any{"type": "string"},
					"genre":        map[string]any{"type": "string"},
					"lang":         map[string]any{"type": "string"},
					"ext":          map[string]any{"type": "string"},
					"year":         map[string]any{"type": "integer"},
					"min_rate":     map[string]any{"type": "integer"},
					"limit":        map[string]any{"type": "integer"},
					"page":         map[string]any{"type": "integer"},
					"torrent_hash": map[string]any{"type": "string"},
					"content_type": map[string]any{"type": "string", "enum": []string{"all", "text", "audio"}},
					"sort":         map[string]any{"type": "string", "enum": []string{"relevance", "title_asc", "year_desc", "series_asc"}},
				},
			},
		},
		{
			"name":        "browse_catalog",
			"description": "Browse the catalog facets (torrents, genres, authors, series, languages) scoped to a torrent.",
			"inputSchema": map[string]any{
				"type": "object",
				"properties": map[string]any{
					"torrent_hash": map[string]any{"type": "string"},
					"section":      map[string]any{"type": "string", "enum": []string{"torrents", "genres", "authors", "series", "languages"}},
					"prefix":       map[string]any{"type": "string"},
					"query":        map[string]any{"type": "string"},
					"limit":        map[string]any{"type": "integer"},
				},
			},
		},
		{
			"name":        "get_book_metadata",
			"description": "Get full metadata and annotation for a book, downloading it from the best source when needed.",
			"inputSchema": map[string]any{
				"type":     "object",
				"required": []string{"book_id"},
				"properties": map[string]any{
					"book_id": map[string]any{"type": "integer"},
				},
			},
		},
		{
			"name":        "get_book_toc",
			"description": "Get the table of contents for a book.",
			"inputSchema": map[string]any{
				"type":     "object",
				"required": []string{"book_id"},
				"properties": map[string]any{
					"book_id": map[string]any{"type": "integer"},
				},
			},
		},
		{
			"name":        "read_book_chapter",
			"description": "Read the text of a chapter by its 1-based index or title.",
			"inputSchema": map[string]any{
				"type":     "object",
				"required": []string{"book_id"},
				"properties": map[string]any{
					"book_id": map[string]any{"type": "integer"},
					"chapter": map[string]any{"type": "integer"},
					"title":   map[string]any{"type": "string"},
				},
			},
		},
	}
}

// ServeStdio serves newline-delimited JSON-RPC on the given streams.
func (s *Server) ServeStdio(ctx context.Context, in io.Reader, out io.Writer) error {
	scanner := bufio.NewScanner(in)
	scanner.Buffer(make([]byte, 64*1024), 16*1024*1024)
	for scanner.Scan() {
		line := bytes.TrimSpace(scanner.Bytes())
		if len(line) == 0 {
			continue
		}
		resp := s.Handle(ctx, line)
		if len(resp) == 0 {
			continue
		}
		if _, err := out.Write(append(resp, '\n')); err != nil {
			return err
		}
	}
	return scanner.Err()
}
