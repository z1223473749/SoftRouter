package main

import (
	"context"
	"crypto/subtle"
	"database/sql"
	"embed"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io/fs"
	"log"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"time"

	_ "modernc.org/sqlite"
	_ "time/tzdata"
)

//go:embed web/dist
var webFiles embed.FS

// A reverse proxy sets this header to restrict an unauthenticated LAN view.
const readOnlyHeader = "X-SoftRouter-Read-Only"

const dailyTrafficDays = 7

type config struct {
	Listen          string      `json:"listen"`
	Database        string      `json:"database"`
	Gateway         string      `json:"gateway"`
	ClashURL        string      `json:"clash_url"`
	StaticHosts     string      `json:"static_hosts_path"`
	DirectWhitelist string      `json:"direct_whitelist_path"`
	ClientCIDRs     []string    `json:"client_cidrs"`
	Nodes           []nodeSpec  `json:"nodes"`
	Groups          []groupSpec `json:"groups"`
	AutoFailover    bool        `json:"auto_failover"`
	SlowMS          int         `json:"slow_ms"`
	ProbeURL        string      `json:"probe_url"`
	QuotaPercent    int         `json:"quota_switch_percent"`
}

type nodeSpec struct {
	ID       string `json:"id"`
	Name     string `json:"name"`
	Region   string `json:"region"`
	Instance string `json:"instance"`
}

type groupSpec struct {
	Tag     string `json:"tag"`
	Primary string `json:"primary"`
}

type quotaInfo struct {
	Pool      string    `json:"pool"`
	Allocated int64     `json:"allocated"`
	Inbound   int64     `json:"inbound"`
	Outbound  int64     `json:"outbound"`
	Used      int64     `json:"used"`
	Shared    bool      `json:"shared"`
	End       time.Time `json:"end"`
	UpdatedAt time.Time `json:"updatedAt"`
}

type nodeView struct {
	ID       string     `json:"id"`
	Name     string     `json:"name"`
	Region   string     `json:"region"`
	Location string     `json:"location"`
	IP       string     `json:"ip"`
	DialIP   string     `json:"dialIp,omitempty"`
	Health   string     `json:"health"`
	Latency  int        `json:"latency"`
	Active   bool       `json:"active"`
	Quota    *quotaInfo `json:"quota"`
}

type connectionRow struct {
	ID       string    `json:"id"`
	Source   string    `json:"source"`
	Target   string    `json:"target"`
	Protocol string    `json:"protocol"`
	Node     string    `json:"node"`
	Up       int64     `json:"up"`
	Down     int64     `json:"down"`
	Seen     time.Time `json:"seen"`
}

type trafficPoint struct {
	Time time.Time `json:"time"`
	Up   int64     `json:"up"`
	Down int64     `json:"down"`
}

type dailyTrafficPoint struct {
	Date  string `json:"date"`
	Total *int64 `json:"total"`
}

type overview struct {
	Demo         bool                `json:"demo"`
	Gateway      string              `json:"gateway"`
	RouterOnline bool                `json:"routerOnline"`
	UpdatedAt    time.Time           `json:"updatedAt"`
	Today        *int64              `json:"today"`
	UploadRate   *float64            `json:"uploadRate"`
	DownloadRate *float64            `json:"downloadRate"`
	Devices      *int                `json:"devices"`
	Nodes        []nodeView          `json:"nodes"`
	Connections  []connectionRow     `json:"connections"`
	Traffic      []trafficPoint      `json:"traffic"`
	DailyTraffic []dailyTrafficPoint `json:"dailyTraffic"`
	Interval     int64               `json:"interval"`
	Groups       int                 `json:"groups"`
	RoutingLabel string              `json:"routingLabel"`
	IPEditable   bool                `json:"ipEditable"`
	Message      string              `json:"message"`
}

type app struct {
	cfg              config
	demo             bool
	db               *sql.DB
	zone             *time.Location
	password         string
	clashSecret      string
	nodeIPSocket     string
	client           *http.Client
	networks         []netip.Prefix
	mu               sync.Mutex
	routeMu          sync.Mutex
	staticDomainsMu  sync.Mutex
	whitelistMu      sync.Mutex
	router           overview
	connections      map[string]connectionRow
	connectionSample map[string]connectionTransfer
	devices          map[string]time.Time
	cloud            map[string]cloudNode
	awsMessage       string
	routingNotice    string
	probes           map[string]probeState
	active           map[string]string
	recovery         routeRecovery
	demoIPApplied    bool
}

func main() {
	if err := run(); err != nil {
		log.Fatal(err)
	}
}

func run() error {
	path := flag.String("config", "config.json", "配置文件路径")
	demo := flag.Bool("demo", false, "使用演示数据")
	listen := flag.String("listen", "", "覆盖监听地址")
	flag.Parse()

	cfg := config{Listen: "127.0.0.1:8780", Database: "traffic.db", Gateway: "192.168.8.23",
		SlowMS: 1500, ProbeURL: "https://www.gstatic.com/generate_204", ClientCIDRs: []string{"192.168.8.0/24"}}
	if !*demo {
		file, err := os.Open(*path)
		if err != nil {
			return fmt.Errorf("打开配置失败，可用 -demo 查看演示: %w", err)
		}
		decoder := json.NewDecoder(file)
		decoder.DisallowUnknownFields()
		err = decoder.Decode(&cfg)
		file.Close()
		if err != nil {
			return fmt.Errorf("读取配置: %w", err)
		}
	}
	if *demo {
		var cleanup func()
		var err error
		cfg.StaticHosts, cleanup, err = demoStaticHosts()
		if err != nil {
			return err
		}
		defer cleanup()
		cfg.DirectWhitelist = filepath.Join(filepath.Dir(cfg.StaticHosts), "direct-whitelist.json")
	}
	if *listen != "" {
		cfg.Listen = *listen
	}
	password := os.Getenv("SOFTROUTER_PASSWORD")
	host, _, err := net.SplitHostPort(cfg.Listen)
	if err != nil {
		return fmt.Errorf("监听地址: %w", err)
	}
	ip := net.ParseIP(host)
	if password == "" && (ip == nil || !ip.IsLoopback()) {
		return errors.New("非回环地址需要设置 SOFTROUTER_PASSWORD")
	}

	dbName := cfg.Database
	if *demo {
		dbName = ":memory:"
	}
	db, err := sql.Open("sqlite", dbName)
	if err != nil {
		return err
	}
	defer db.Close()
	db.SetMaxOpenConns(1)
	if _, err := db.Exec(`
		CREATE TABLE IF NOT EXISTS traffic (time INTEGER PRIMARY KEY, up INTEGER NOT NULL, down INTEGER NOT NULL);
		CREATE TABLE IF NOT EXISTS settings (name TEXT PRIMARY KEY, value TEXT NOT NULL);
	`); err != nil {
		return err
	}
	zone, err := time.LoadLocation("Asia/Shanghai")
	if err != nil {
		return err
	}
	a := &app{
		cfg: cfg, demo: *demo, password: password, clashSecret: os.Getenv("SOFTROUTER_CLASH_SECRET"),
		nodeIPSocket: os.Getenv("SOFTROUTER_NODE_IP_SOCKET"),
		db:           db, zone: zone, client: &http.Client{Timeout: 6 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }},
		router:      overview{Gateway: cfg.Gateway, Connections: []connectionRow{}},
		connections: map[string]connectionRow{}, devices: map[string]time.Time{},
		cloud: map[string]cloudNode{}, probes: map[string]probeState{}, active: map[string]string{},
	}
	if err := a.validate(); err != nil {
		return err
	}
	if cfg.DirectWhitelist != "" {
		if cfg.StaticHosts != "" && filepath.Clean(cfg.StaticHosts) == filepath.Clean(cfg.DirectWhitelist) {
			return errors.New("静态域名与白名单需要分别配置文件路径")
		}
		if err := initDirectWhitelist(cfg.DirectWhitelist, a.demo); err != nil {
			return fmt.Errorf("初始化白名单: %w", err)
		}
	}
	if _, err := db.Exec(`DELETE FROM settings WHERE name = 'selected'`); err != nil {
		return err
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	if !a.demo {
		if cfg.StaticHosts != "" {
			go a.monitorStaticDomains(ctx)
		}
		if cfg.ClashURL != "" {
			go a.collectRouter(ctx)
			go a.monitorRoutes(ctx)
		}
		if len(cfg.Nodes) > 0 {
			go a.collectAWS(ctx)
		}
	}

	assets, err := fs.Sub(webFiles, "web/dist")
	if err != nil {
		return err
	}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/overview", a.handleOverview)
	mux.HandleFunc("POST /api/node-ip", a.handleNodeIP)
	a.registerStaticDomains(mux)
	a.registerDirectWhitelist(mux)
	mux.Handle("GET /", http.FileServerFS(assets))
	server := &http.Server{Addr: cfg.Listen, Handler: a.protect(mux), ReadHeaderTimeout: 5 * time.Second}
	go func() {
		<-ctx.Done()
		shutdown, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		server.Shutdown(shutdown)
	}()
	log.Printf("SoftRouter http://%s", cfg.Listen)
	err = server.ListenAndServe()
	if errors.Is(err, http.ErrServerClosed) {
		return nil
	}
	return err
}

func (a *app) validate() error {
	nodes := make(map[string]bool)
	for _, node := range a.cfg.Nodes {
		if node.ID == "" || nodes[node.ID] || node.Region == "" || node.Instance == "" || node.Name == "" {
			return errors.New("每个节点需要唯一 id、name、region 和 instance")
		}
		nodes[node.ID] = true
	}
	groups := make(map[string]bool)
	for _, group := range a.cfg.Groups {
		if !nodes[group.Primary] || group.Tag == "" || groups[group.Tag] {
			return errors.New("每个出站组需要唯一 tag 和已配置的 primary 节点")
		}
		groups[group.Tag] = true
	}
	for _, cidr := range a.cfg.ClientCIDRs {
		prefix, err := netip.ParsePrefix(cidr)
		if err != nil {
			return fmt.Errorf("设备 CIDR %s: %w", cidr, err)
		}
		a.networks = append(a.networks, prefix)
	}
	if a.cfg.QuotaPercent < 0 || a.cfg.QuotaPercent > 100 || a.cfg.SlowMS < 1 {
		return errors.New("quota_switch_percent 需为 0 至 100，slow_ms 需大于 0")
	}
	return nil
}

func (a *app) protect(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("X-Frame-Options", "DENY")
		w.Header().Set("Referrer-Policy", "no-referrer")
		if strings.HasPrefix(r.URL.Path, "/api/") {
			w.Header().Set("Cache-Control", "no-store")
		}
		if a.password == "" {
			host := r.Host
			if value, _, err := net.SplitHostPort(host); err == nil {
				host = value
			}
			ip := net.ParseIP(host)
			if host != "localhost" && (ip == nil || !ip.IsLoopback()) {
				http.Error(w, "无效的访问地址", http.StatusForbidden)
				return
			}
		}
		if a.password != "" {
			user, password, ok := r.BasicAuth()
			if !ok || user != "admin" || subtle.ConstantTimeCompare([]byte(password), []byte(a.password)) != 1 {
				w.Header().Set("WWW-Authenticate", `Basic realm="SoftRouter", charset="UTF-8"`)
				http.Error(w, "需要登录", http.StatusUnauthorized)
				return
			}
		}
		writes := r.Method == http.MethodPost || r.Method == http.MethodPut || r.Method == http.MethodDelete
		if writes && r.Header.Get("Origin") != "" {
			origin, err := url.Parse(r.Header.Get("Origin"))
			if err != nil || origin.Host != r.Host {
				http.Error(w, "来源不匹配", http.StatusForbidden)
				return
			}
		}
		next.ServeHTTP(w, r)
	})
}

func (a *app) handleOverview(w http.ResponseWriter, r *http.Request) {
	count, seconds := rangeInfo(r.URL.Query().Get("range"))
	includeConnections := r.URL.Query().Get("connections") != "0"
	now := time.Now()
	a.mu.Lock()
	view := a.router
	view.Nodes = a.nodesLocked(now)
	view.Message = strings.TrimSpace(strings.Join([]string{view.Message, a.awsMessage, a.routingNotice}, " "))
	groupNodes := map[string]bool{}
	for _, id := range a.active {
		groupNodes[id] = true
	}
	view.Groups = len(groupNodes)
	view.RoutingLabel = a.routingLabel(view, now)
	demoIPApplied := a.demoIPApplied
	a.mu.Unlock()
	view.Interval = seconds
	if a.demo {
		view = demoOverview(a.zone, count, seconds, includeConnections)
		if demoIPApplied {
			view.Nodes[1].DialIP = demoNewIP
		}
	} else {
		series, daily, err := a.traffic(r.Context(), now, count, seconds)
		if err != nil {
			log.Printf("读取流量记录: %v", err)
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "读取流量记录失败"})
			return
		}
		view.Traffic, view.DailyTraffic, view.Today = series, daily, daily[len(daily)-1].Total
		a.loadDialIPs(r.Context(), &view)
	}
	if r.Header.Get(readOnlyHeader) == "1" {
		view.IPEditable = false
	}
	if !includeConnections {
		view.Connections = nil
	}
	writeJSON(w, http.StatusOK, view)
}

func rangeInfo(name string) (int, int64) {
	switch name {
	case "1h":
		return 20, 180
	case "7d":
		return 42, 14400
	default:
		return 48, 1800
	}
}

func (a *app) traffic(ctx context.Context, now time.Time, count int, seconds int64) ([]trafficPoint, []dailyTrafficPoint, error) {
	last := now.Unix() / seconds * seconds
	start := last - int64(count-1)*seconds
	rows, err := a.db.QueryContext(ctx, `SELECT time / ? * ? AS bucket, SUM(up), SUM(down) FROM traffic
		WHERE time >= ? AND time <= ? GROUP BY bucket ORDER BY bucket`, seconds, seconds, start, now.Unix())
	if err != nil {
		return nil, nil, err
	}
	series := make([]trafficPoint, count)
	for i := range series {
		series[i].Time = time.Unix(start+int64(i)*seconds, 0)
	}
	hasSamples := false
	for rows.Next() {
		var stamp, up, down int64
		if err := rows.Scan(&stamp, &up, &down); err != nil {
			rows.Close()
			return nil, nil, err
		}
		index := (stamp - start) / seconds
		if index >= 0 && index < int64(len(series)) {
			series[index].Up, series[index].Down = up, down
			hasSamples = true
		}
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return nil, nil, err
	}
	if !hasSamples {
		series = nil
	}
	daily, err := a.dailyTraffic(ctx, now)
	return series, daily, err
}

func (a *app) dailyTraffic(ctx context.Context, now time.Time) ([]dailyTrafficPoint, error) {
	local := now.In(a.zone)
	midnight := time.Date(local.Year(), local.Month(), local.Day(), 0, 0, 0, 0, a.zone)
	first := midnight.AddDate(0, 0, 1-dailyTrafficDays)
	// Recent calendar days in Asia/Shanghai use a fixed UTC+8 offset.
	rows, err := a.db.QueryContext(ctx, `
		WITH RECURSIVE days(day) AS (
			VALUES (?) UNION ALL SELECT day + 86400 FROM days WHERE day < ?
		)
		SELECT day, (SELECT SUM(up + down) FROM traffic WHERE time >= day AND time < day + 86400 AND time <= ?)
		FROM days ORDER BY day`, first.Unix(), midnight.Unix(), now.Unix())
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	daily := make([]dailyTrafficPoint, 0, dailyTrafficDays)
	for rows.Next() {
		var day int64
		var total sql.NullInt64
		if err := rows.Scan(&day, &total); err != nil {
			return nil, err
		}
		point := dailyTrafficPoint{Date: time.Unix(day, 0).In(a.zone).Format(time.DateOnly)}
		if total.Valid {
			point.Total = &total.Int64
		}
		daily = append(daily, point)
	}
	return daily, rows.Err()
}

func (a *app) nodesLocked(now time.Time) []nodeView {
	nodes := make([]nodeView, 0, len(a.cfg.Nodes))
	for _, spec := range a.cfg.Nodes {
		cloud := a.cloud[spec.ID]
		probe := a.probes[spec.ID]
		health := probe.status
		if health == "" {
			health = "unknown"
		}
		active := false
		for _, id := range a.active {
			active = active || id == spec.ID
		}
		quota := cloud.quota
		if quota != nil && !now.Before(quota.End) {
			quota = nil
		}
		nodes = append(nodes, nodeView{ID: spec.ID, Name: spec.Name, Region: spec.Region, Location: cloud.location, IP: cloud.ip,
			Health: health, Latency: probe.latency, Active: active, Quota: quota})
	}
	return nodes
}

func writeJSON(w http.ResponseWriter, status int, value any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	json.NewEncoder(w).Encode(value)
}
