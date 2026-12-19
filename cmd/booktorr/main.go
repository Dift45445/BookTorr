package main

import (
	"bufio"
	"bytes"
	"context"
	"flag"
	"fmt"
	"log"
	"net"
	"net/http"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/anacrolix/torrent/metainfo"

	"booktorr/internal/api"
	"booktorr/internal/db"
	"booktorr/internal/discovery"
	"booktorr/internal/events"
	"booktorr/internal/extractor"
	"booktorr/internal/mcp"
	"booktorr/internal/torrent"
	"booktorr/internal/update"
	"booktorr/internal/version"
	"booktorr/web"
)

type runOptions struct {
	Host          string
	Port          int
	Addr          string
	DataDir       string
	CacheDir      string
	BTPort        int
	UPnP          bool
	OpenBrowser   bool
	UploadLimitKB int
	OPDSOnly      bool
	CacheMB       int
	Auth          string
	UpdateURL     string
	BTPortSet     bool
	UPnPSet       bool
	HostSet       bool
	AddrSet       bool
}

func main() {
	var opts runOptions
	var opdsOnly bool
	flag.IntVar(&opts.Port, "port", 8090, "HTTP port")
	flag.StringVar(&opts.Host, "host", "0.0.0.0", "HTTP listen host (default: 0.0.0.0 in LAN host mode, 127.0.0.1 when host mode is off)")
	flag.StringVar(&opts.Addr, "addr", "", "HTTP listen address host:port (overrides -host/-port)")
	flag.StringVar(&opts.DataDir, "dir", "./data", "data directory")
	flag.StringVar(&opts.CacheDir, "cache-dir", "", "torrent cache directory (default: <dir>/torrent_cache)")
	flag.IntVar(&opts.BTPort, "bt-port", 42069, "BitTorrent listen port (0 for random)")
	flag.BoolVar(&opts.UPnP, "upnp", false, "try UPnP/NAT-PMP port mapping for BitTorrent")
	flag.BoolVar(&opts.OpenBrowser, "open-browser", true, "open the Web UI in the default browser")
	flag.IntVar(&opts.UploadLimitKB, "upload-limit", 0, "max upload/seeding rate in KiB/s (0 = unlimited)")
	flag.BoolVar(&opdsOnly, "opds-only", false, "serve only the OPDS catalog (headless mode)")
	flag.IntVar(&opts.CacheMB, "cache-mb", 0, "torrent cache limit in megabytes (0 keeps the saved value)")
	flag.StringVar(&opts.Auth, "auth", "", "HTTP Basic Auth as user:pass, or off")
	flag.StringVar(&opts.UpdateURL, "update-url", "", "update manifest URL (default GitHub Releases latest.json)")
	var mcpMode bool
	flag.BoolVar(&mcpMode, "mcp", false, "run the read-only MCP server over stdio")
	flag.Parse()
	flag.Visit(func(f *flag.Flag) {
		switch f.Name {
		case "bt-port":
			opts.BTPortSet = true
		case "upnp":
			opts.UPnPSet = true
		case "host":
			opts.HostSet = true
		case "addr":
			opts.AddrSet = true
		}
	})

	opts.OPDSOnly = opdsOnly || envBool("BOOKTORR_OPDS_ONLY")
	if strings.TrimSpace(opts.UpdateURL) == "" {
		opts.UpdateURL = strings.TrimSpace(os.Getenv("BOOKTORR_UPDATE_URL"))
	}
	if opts.OPDSOnly {
		opts.OpenBrowser = false
	}
	initConsoleUTF8()
	ensureDNS()

	if err := ensureClassicStorageIO(mcpMode); err != nil {
		log.Fatalf("booktorr: storage I/O: %v", err)
	}
	if mcpMode {
		if err := runMCP(opts.DataDir, opts.BTPort, opts.UPnP); err != nil {
			log.Fatalf("booktorr mcp: %v", err)
		}
		return
	}
	if err := run(opts); err != nil {
		log.Fatalf("booktorr: %v", err)
	}
}

func envBool(name string) bool {
	switch strings.ToLower(strings.TrimSpace(os.Getenv(name))) {
	case "1", "true", "yes", "on":
		return true
	default:
		return false
	}
}

// opdsCacheSizeKB returns the SQLite page cache for the selected mode. Headless
// OPDS servers usually run on boards with 1 GiB of RAM, so the cache is halved.
func opdsCacheSizeKB(opdsOnly bool) int {
	if opdsOnly {
		return -8192
	}
	return 0
}

const (
	storageIOEnv = "TORRENT_STORAGE_DEFAULT_FILE_IO"
	reexecEnv    = "BOOKTORR_STORAGE_IO_REEXEC"
)

// ensureClassicStorageIO restarts the process with anacrolix's classic file I/O.
// The mmap backend truncates files to their full size and can exhaust the disk
// during selective ZIP extraction. The environment is read by the storage
// package during init, so it must be set before the process starts.
func ensureClassicStorageIO(waitForChild bool) error {
	if strings.EqualFold(os.Getenv(storageIOEnv), "classic") {
		return nil
	}
	if os.Getenv(reexecEnv) == "1" {
		return fmt.Errorf("%s was not set by re-exec", storageIOEnv)
	}
	exe, err := os.Executable()
	if err != nil {
		return fmt.Errorf("resolve executable: %w", err)
	}
	_ = os.Unsetenv(storageIOEnv)
	env := append(os.Environ(), storageIOEnv+"=classic", reexecEnv+"=1")
	if err := restartWithClassicIO(exe, os.Args[1:], env, waitForChild); err != nil {
		return fmt.Errorf("restart with classic storage I/O: %w", err)
	}
	return nil
}

func runMCP(dataDir string, btPort int, enableUPnP bool) error {
	absDir, err := filepath.Abs(dataDir)
	if err != nil {
		return fmt.Errorf("resolve data dir: %w", err)
	}
	cacheDir := filepath.Join(absDir, "torrent_cache")
	booksDir := filepath.Join(absDir, "my_books")
	for _, dir := range []string{absDir, cacheDir, booksDir, filepath.Join(absDir, "inpx"), filepath.Join(absDir, "torrents")} {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			return fmt.Errorf("create %s: %w", dir, err)
		}
	}
	database, err := db.Open(filepath.Join(absDir, "booktorr.db"))
	if err != nil {
		return fmt.Errorf("open database: %w", err)
	}
	defer database.Close()
	broker := events.New()
	mgr, err := torrent.New(torrent.Config{
		DataDir:    absDir,
		CacheDir:   cacheDir,
		ListenPort: btPort,
		EnableUPnP: enableUPnP,
		Broker:     broker,
	}, database)
	if err != nil {
		return fmt.Errorf("start torrent manager: %w", err)
	}
	defer mgr.Close()
	shelf, err := extractor.NewService(database, mgr, booksDir)
	if err != nil {
		return fmt.Errorf("start shelf service: %w", err)
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	log.Printf("BookTorr MCP stdio ready (data: %s)", absDir)
	return mcp.New(database, mgr, shelf).ServeStdio(ctx, os.Stdin, os.Stdout)
}

func run(opts runOptions) error {
	absDir, err := filepath.Abs(opts.DataDir)
	if err != nil {
		return fmt.Errorf("resolve data dir: %w", err)
	}
	cacheDir := strings.TrimSpace(opts.CacheDir)
	if cacheDir == "" {
		cacheDir = filepath.Join(absDir, "torrent_cache")
	} else if !filepath.IsAbs(cacheDir) {
		cacheDir = filepath.Join(absDir, cacheDir)
	}
	booksDir := filepath.Join(absDir, "my_books")
	torrentsDir := filepath.Join(absDir, "torrents")
	for _, dir := range []string{absDir, cacheDir, booksDir, filepath.Join(absDir, "inpx"), torrentsDir} {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			return fmt.Errorf("create %s: %w", dir, err)
		}
	}

	database, err := db.OpenWithOptions(filepath.Join(absDir, "booktorr.db"), db.OpenOptions{
		// Headless OPDS boxes (Raspberry Pi, routers) get a smaller page cache.
		CacheSizeKB: opdsCacheSizeKB(opts.OPDSOnly),
	})
	if err != nil {
		return fmt.Errorf("open database: %w", err)
	}
	defer database.Close()
	if !opts.BTPortSet {
		if raw, err := database.GetSetting("torrent_bt_port"); err == nil {
			if port, parseErr := strconv.Atoi(strings.TrimSpace(raw)); parseErr == nil && port >= 0 && port <= 65535 {
				opts.BTPort = port
			}
		}
	}
	if !opts.UPnPSet {
		if raw, err := database.GetSetting("torrent_bt_upnp"); err == nil {
			opts.UPnP = truthy(raw)
		}
	}
	if err := applyHostModeBinding(database, &opts); err != nil {
		return fmt.Errorf("apply LAN host mode: %w", err)
	}

	broker := events.New()
	mgr, err := torrent.New(torrent.Config{
		DataDir:       absDir,
		CacheDir:      cacheDir,
		ListenPort:    opts.BTPort,
		EnableUPnP:    opts.UPnP,
		UploadLimitKB: opts.UploadLimitKB,
		Broker:        broker,
	}, database)
	if err != nil {
		return fmt.Errorf("start torrent manager: %w", err)
	}
	defer mgr.Close()
	_ = database.SetSetting("torrent_bt_port", strconv.Itoa(opts.BTPort))
	_ = database.SetSetting("torrent_bt_upnp", strconv.FormatBool(opts.UPnP))

	shelf, err := extractor.NewService(database, mgr, booksDir)
	if err != nil {
		return fmt.Errorf("start shelf service: %w", err)
	}

	server := api.NewServer(database, mgr, shelf, broker, web.FS(), absDir)
	server.OPDSOnly = opts.OPDSOnly
	server.Update = update.New(update.Config{
		ManifestURL:    opts.UpdateURL,
		DataDir:        absDir,
		CurrentVersion: version.Version,
		CurrentChannel: version.Channel,
		Platform:       version.Platform(),
	})
	if err := server.ApplyStartupSettings(opts.CacheMB, opts.Auth); err != nil {
		return err
	}
	if opts.CacheMB <= 0 {
		if saved, err := database.GetSetting("cache_limit_mb"); err == nil {
			if mb, _ := strconv.Atoi(strings.TrimSpace(saved)); mb > 0 {
				mgr.SetCacheLimitMB(int64(mb))
			}
		}
	}

	addr, port, err := listenAddress(opts)
	if err != nil {
		return err
	}
	server.ListenPort = port
	httpServer := &http.Server{
		Handler:           server.Handler(),
		ReadHeaderTimeout: 15 * time.Second,
		IdleTimeout:       5 * time.Minute,
	}
	ln, err := net.Listen("tcp", addr)
	if err != nil {
		return fmt.Errorf("listen on %s: %w", addr, err)
	}

	printBanner(database, mgr, server, port, opts.OPDSOnly, absDir)
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	if server.HostModeEnabled() {
		responder := discovery.NewResponder(discovery.DefaultPort, func() (discovery.Info, bool) {
			if !server.HostModeEnabled() {
				return discovery.Info{}, false
			}
			return discovery.Info{
				ID:           server.InstanceID(),
				Name:         server.HostName(),
				Port:         port,
				AuthRequired: server.AuthRequired(),
				Version:      version.Version,
				Platform:     runtime.GOOS,
			}, true
		})
		if err := responder.Start(ctx); err != nil {
			log.Printf("booktorr: LAN discovery responder: %v", err)
		} else {
			defer responder.Close()
		}
	}

	go runConsole(ctx, database, mgr, server, port, opts.OPDSOnly)
	go autoImportTorrents(ctx, database, mgr, torrentsDir)

	serveErr := make(chan error, 1)
	go func() {
		serveErr <- httpServer.Serve(ln)
	}()

	if opts.OpenBrowser && !opts.OPDSOnly {
		go openBrowser(fmt.Sprintf("http://127.0.0.1:%d", port))
	}

	select {
	case <-ctx.Done():
		fmt.Println("BookTorr: завершение работы…")
	case err := <-serveErr:
		if err != nil && err != http.ErrServerClosed {
			return err
		}
		return nil
	}

	shutdownCtx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	if err := httpServer.Shutdown(shutdownCtx); err != nil {
		log.Printf("booktorr: http shutdown: %v", err)
	}
	return nil
}

func listenAddress(opts runOptions) (string, int, error) {
	if strings.TrimSpace(opts.Addr) != "" {
		addr := strings.TrimSpace(opts.Addr)
		if !strings.Contains(addr, ":") {
			port, err := strconv.Atoi(addr)
			if err != nil {
				return "", 0, fmt.Errorf("invalid -addr %q", addr)
			}
			return net.JoinHostPort("0.0.0.0", strconv.Itoa(port)), port, nil
		}
		host, portText, err := net.SplitHostPort(addr)
		if err != nil {
			return "", 0, fmt.Errorf("invalid -addr %q: %w", addr, err)
		}
		port, err := strconv.Atoi(portText)
		if err != nil || port < 1 || port > 65535 {
			return "", 0, fmt.Errorf("invalid port in -addr %q", addr)
		}
		if host == "" {
			host = "0.0.0.0"
		}
		return net.JoinHostPort(host, strconv.Itoa(port)), port, nil
	}
	if opts.Port < 1 || opts.Port > 65535 {
		return "", 0, fmt.Errorf("invalid port %d", opts.Port)
	}
	host := strings.TrimSpace(opts.Host)
	if host == "" {
		host = "0.0.0.0"
	}
	return net.JoinHostPort(host, strconv.Itoa(opts.Port)), opts.Port, nil
}

const consoleArt = `████   ███   ███  █   █ █████  ███  ████  ████
█░░░█ █ ░░█ █ ░░█ █░ █ ░ ░█░░░█ ░░█ █░░░█ █░░░█
████░░█░ ░█░█░ ░█░███ ░ ░ █░░░█░ ░█░████░░████░░
█░░░█ █░░ █░█░░ █░█░░█ ░  █░░ █░░ █░█░░█░ █░░█░ ░
████░░ ███ ░░███ ░█░░░█   █░░  ███ ░█░░░█░█░░░█░
 ░░░░ ░ ░░░ ░ ░░░ ░░░  ░   ░░   ░░░ ░░░  ░ ░░  ░
  ░░░░   ░░░   ░░░  ░   ░   ░    ░░░  ░   ░ ░   ░`

func printBanner(database *db.DB, mgr *torrent.Manager, server *api.Server, port int, opdsOnly bool, dataDir string) {
	auth := "выключена"
	if values, err := database.GetSettings(); err == nil && truthy(values["auth_enabled"]) {
		auth = "включена (" + values["auth_user"] + ")"
	}
	mode := "Web UI + OPDS"
	if opdsOnly {
		mode = "только OPDS"
	}
	fmt.Println(consoleArt)
	fmt.Println()
	fmt.Println("BookTorr")
	hostMode := server != nil && server.HostModeEnabled()
	hostLabel := "выключен (доступ только с этого устройства)"
	if hostMode {
		hostLabel = "включён (доступен в локальной сети)"
	}
	fmt.Printf("  Версия: %s\n", version.Display())
	fmt.Printf("  Режим: %s\n", mode)
	fmt.Printf("  Хост локальной сети: %s\n", hostLabel)
	for _, u := range serverURLs(port, hostMode) {
		fmt.Printf("  Адрес: %s\n", u)
	}
	for _, u := range opdsURLs(port, hostMode) {
		fmt.Printf("  OPDS:  %s\n", u)
	}
	fmt.Printf("  Авторизация: %s\n", auth)
	fmt.Printf("  Подключено клиентов: %d\n", server.ConnectedClients())
	fmt.Printf("  Кэш: %d МБ\n", mgr.CacheLimitMB())
	fmt.Printf("  Данные: %s\n", dataDir)
}

// applyHostModeBinding keeps the persisted LAN host mode setting and the HTTP
// listen address in sync. Explicit -host/-addr flags win and update the
// setting; without flags the saved host_mode decides between loopback-only
// (default) and all interfaces.
func applyHostModeBinding(database *db.DB, opts *runOptions) error {
	if opts.HostSet || opts.AddrSet {
		host := opts.Host
		if opts.AddrSet {
			host = listenHostFromAddr(opts.Addr)
		}
		enabled := !isLoopbackListenHost(host)
		return database.SetSetting("host_mode", strconv.FormatBool(enabled))
	}
	raw, err := database.GetSetting("host_mode")
	if err == nil && strings.TrimSpace(raw) != "" && !truthy(raw) {
		opts.Host = "127.0.0.1"
	} else {
		// Fresh installs are hosts by default so LAN discovery works right away.
		opts.Host = "0.0.0.0"
	}
	return nil
}

func listenHostFromAddr(addr string) string {
	addr = strings.TrimSpace(addr)
	if addr == "" || !strings.Contains(addr, ":") {
		return ""
	}
	host, _, err := net.SplitHostPort(addr)
	if err != nil {
		return addr
	}
	return host
}

func isLoopbackListenHost(host string) bool {
	host = strings.TrimSpace(strings.Trim(strings.ToLower(host), "[]"))
	if host == "" {
		return false
	}
	if host == "localhost" {
		return true
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}

func serverURLs(port int, hostMode bool) []string {
	if !hostMode {
		return []string{fmt.Sprintf("http://127.0.0.1:%d", port)}
	}
	return api.AppURLs(port)
}

func opdsURLs(port int, hostMode bool) []string {
	out := make([]string, 0)
	for _, u := range serverURLs(port, hostMode) {
		out = append(out, u+"/opds")
	}
	return out
}

func truthy(value string) bool {
	switch strings.ToLower(strings.TrimSpace(value)) {
	case "1", "true", "yes", "on":
		return true
	default:
		return false
	}
}

func runConsole(ctx context.Context, database *db.DB, mgr *torrent.Manager, server *api.Server, port int, opdsOnly bool) {
	scanner := bufio.NewScanner(os.Stdin)
	fmt.Println("Введите help для списка команд.")
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if line == "" {
			continue
		}
		fields := strings.Fields(line)
		cmd := strings.ToLower(fields[0])
		switch cmd {
		case "help", "?":
			fmt.Println("Команды: status|ip, clients, cache <МБ>, auth [user:pass|off], clear, vacuum, help")
		case "status", "ip":
			hostMode := server != nil && server.HostModeEnabled()
			fmt.Printf("Режим: %s\n", map[bool]string{true: "только OPDS", false: "Web UI + OPDS"}[opdsOnly])
			fmt.Printf("Хост локальной сети: %s\n", map[bool]string{true: "включён", false: "выключен"}[hostMode])
			for _, u := range serverURLs(port, hostMode) {
				fmt.Printf("UI:   %s\n", u)
			}
			for _, u := range opdsURLs(port, hostMode) {
				fmt.Printf("OPDS: %s\n", u)
			}
			values, _ := database.GetSettings()
			auth := "выключена"
			if truthy(values["auth_enabled"]) {
				auth = "включена (" + values["auth_user"] + ")"
			}
			fmt.Printf("Авторизация: %s\nПодключено клиентов: %d\nКэш: %d МБ\n", auth, server.ConnectedClients(), mgr.CacheLimitMB())
		case "clients":
			fmt.Printf("Подключено клиентов: %d\n", server.ConnectedClients())
		case "cache":
			if len(fields) < 2 {
				fmt.Printf("Кэш: %d МБ\n", mgr.CacheLimitMB())
				continue
			}
			mb, err := strconv.Atoi(fields[1])
			if err != nil || mb < 0 {
				fmt.Println("Укажите размер кэша в мегабайтах.")
				continue
			}
			mgr.SetCacheLimitMB(int64(mb))
			_ = database.SetSetting("cache_limit_mb", strconv.Itoa(mb))
			fmt.Printf("Кэш: %d МБ\n", mb)
		case "auth":
			if len(fields) < 2 {
				values, _ := database.GetSettings()
				fmt.Printf("Авторизация: %s\n", map[bool]string{true: "включена (" + values["auth_user"] + ")", false: "выключена"}[truthy(values["auth_enabled"])])
				continue
			}
			value := strings.Join(fields[1:], " ")
			if strings.EqualFold(value, "off") {
				_ = database.SetSetting("auth_enabled", "false")
				fmt.Println("Авторизация выключена.")
				continue
			}
			user, pass, ok := strings.Cut(value, ":")
			if !ok || strings.TrimSpace(user) == "" || pass == "" {
				fmt.Println("Формат: auth user:pass или auth off")
				continue
			}
			_ = database.SetSettings(db.Settings{
				"auth_enabled": "true", "auth_user": strings.TrimSpace(user), "auth_pass": pass,
			})
			fmt.Printf("Авторизация включена для %s.\n", user)
		case "clear":
			freed, cleared := mgr.ClearCache()
			fmt.Printf("Очищено данных: %d МБ, на диске освобождено: %d МБ\n", cleared>>20, freed>>20)
		case "vacuum":
			fmt.Println("Оптимизация базы…")
			if err := database.Vacuum(); err != nil {
				fmt.Printf("Ошибка: %v\n", err)
				continue
			}
			fmt.Println("Готово.")
		default:
			fmt.Printf("Неизвестная команда: %s (help)\n", cmd)
		}
		_ = ctx
	}
}

func autoImportTorrents(ctx context.Context, database *db.DB, mgr *torrent.Manager, dir string) {
	importedDir := filepath.Join(dir, "imported")
	_ = os.MkdirAll(importedDir, 0o755)
	scan := func() {
		entries, err := os.ReadDir(dir)
		if err != nil {
			return
		}
		for _, entry := range entries {
			if entry.IsDir() || !strings.EqualFold(filepath.Ext(entry.Name()), ".torrent") {
				continue
			}
			path := filepath.Join(dir, entry.Name())
			data, err := os.ReadFile(path)
			if err != nil {
				continue
			}
			mi, err := metainfo.Load(bytes.NewReader(data))
			if err != nil {
				_ = os.Rename(path, filepath.Join(importedDir, entry.Name()+".bad"))
				continue
			}
			hash := mi.HashInfoBytes().HexString()
			if mgr.IsReplacing(hash) {
				// ReplaceRoot removes the old row before deleting its
				// .torrent; importing it now would resurrect the old root.
				continue
			}
			if _, err := database.GetTorrentByHash(hash); err == nil {
				// The manager keeps its own copy of known torrents in this
				// directory; never move those.
				continue
			}
			if _, err := mgr.AddTorrentBytes(data); err != nil {
				log.Printf("auto-import %s: %v", entry.Name(), err)
				continue
			}
			_ = os.Rename(path, filepath.Join(importedDir, entry.Name()))
			fmt.Printf("Автоподхват: %s\n", entry.Name())
		}
	}
	scan()
	ticker := time.NewTicker(30 * time.Second)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			scan()
		}
	}
}

func openBrowser(url string) {
	var cmd *exec.Cmd
	switch runtime.GOOS {
	case "windows":
		cmd = exec.Command("rundll32", "url.dll,FileProtocolHandler", url)
	case "darwin":
		cmd = exec.Command("open", url)
	default:
		cmd = exec.Command("xdg-open", url)
	}
	if err := cmd.Start(); err != nil {
		log.Printf("booktorr: open browser: %v", err)
	}
}
