// Render 版启动器。
//
// 启动顺序:
//  1. 读取配置、检查环境变量
//  2. 生成 Litestream 配置,并【先从对象存储恢复数据库】(Render 免费层每次唤醒磁盘都是空的)
//     - 对象存储里有备份却恢复失败 => 重试,仍失败就退出,绝不让项目用空数据启动
//     - 对象存储里还没有备份(第一次部署) => 安静跳过,项目以空数据启动
//  3. 启动各个项目
//  4. 启动 Litestream,把数据库的变化持续复制到对象存储
//  5. 按路径把请求转发给各个项目;/__health 由启动器自己回答,不唤醒任何项目
//
// 收到 SIGTERM(重启、重新部署)时:先停项目,再让 Litestream 做最后一次同步,然后退出。
//
// ============================ 怎么添加项目 C ============================
// 不需要改这个文件。要改的是:
//   1. versions.env       加 C 的版本号或镜像
//   2. Dockerfile         把 C 的程序放进 /app/apps/C/ (文件里有项目 C 的注释示例)
//   3. config__projects.json  把示例 project-c 改成真实配置,enabled 设为 true
//   4. README.md          把路径、端口、环境变量补进表格
// 详细步骤和字段说明见 README.md 的“增加项目 C”。
// =======================================================================
package main

import (
	"context"
	"encoding/json"
	"fmt"
	"log"
	"net"
	"net/http"
	"net/http/httputil"
	"net/url"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"
)

// ---------------------------------------------------------------- 配置

type Config struct {
	ListenDefault            string     `json:"listenDefault"`            // 没有 PORT 环境变量时的对外端口
	RestoreRetries           int        `json:"restoreRetries"`           // 恢复失败时的重试次数
	RestoreRetryDelaySeconds int        `json:"restoreRetryDelaySeconds"` // 每次重试前等多久
	StartTimeoutSeconds      int        `json:"startTimeoutSeconds"`      // 等项目开始监听端口的最长时间
	Projects                 []*Project `json:"projects"`
}

type Project struct {
	Name    string `json:"name"`    // 项目名,也是数据文件夹名:/app/data/<name>/
	Enabled bool   `json:"enabled"` // false = 完全忽略
	Port    int    `json:"port"`    // 项目只在容器内部监听的端口,各项目不能重复
	Route   string `json:"route"`   // 对外路径
	Routes  []string `json:"routes"` // 额外路径
	// 路径写法: "/xxx" 该前缀下所有路径; "=/xxx" 只匹配这一个路径; "~/xxx" 原样前缀(后面不要求是 /)
	StripPrefix bool              `json:"stripPrefix"` // 转发前去掉 route 前缀(项目自己不认前缀时用)
	Bin         string            `json:"bin"`         // 程序文件名,默认与项目同名,位于 /app/apps/<name>/
	Args        []string          `json:"args"`        // 启动参数,里面的 ${DATA} 会展开成数据目录
	Env         map[string]string `json:"env"`         // 只给这个项目设置的环境变量(优先级最高)
	RequireEnv  map[string]int    `json:"requireEnv"`  // 必须设置的环境变量及最小长度(写 nibrun/Render 里的名字,带前缀)
	// 环境变量前缀:默认是"项目名大写_"。在 Render 里设置 PROJECTC_DATABASE_URL,项目 C 收到的是 DATABASE_URL。
	// 设为空字符串表示不转换(项目自己用的就是带前缀的名字,如 Slash 的 SLASH_*)。
	EnvPrefix *string  `json:"envPrefix"`
	Dirs      []string `json:"dirs"`      // 启动前要创建的文件夹,相对 /app/data/<name>/
	Databases []string `json:"databases"` // 需要持续备份的 SQLite 文件,相对 /app/data/<name>/
}

var (
	cfg     Config
	root    string // 默认 /app
	dataDir string // 默认 /app/data
	runDir  string // 默认 /tmp/launcher,放生成的临时文件(含配置,不放进数据目录)

	mu           sync.Mutex
	shuttingDown bool
	procs        []*proc
	lsCmd        *exec.Cmd
	exitCh       = make(chan string, 8)
)

type proc struct {
	p    *Project
	cmd  *exec.Cmd
	done chan struct{}
}

func env(k, def string) string {
	if v := os.Getenv(k); v != "" {
		return v
	}
	return def
}

func must(err error) {
	if err != nil {
		log.Fatal(err)
	}
}

func q(s string) string { b, _ := json.Marshal(s); return string(b) }

func expand(s string) string {
	return os.Expand(s, func(k string) string {
		if k == "DATA" {
			return dataDir
		}
		return os.Getenv(k)
	})
}

func (p *Project) binPath() string {
	b := p.Bin
	if b == "" {
		b = p.Name
	}
	if filepath.IsAbs(b) {
		return b
	}
	return filepath.Join(root, "apps", p.Name, b)
}

func (p *Project) dir() string { return filepath.Join(dataDir, p.Name) }

func (p *Project) prefix() string {
	if p.EnvPrefix != nil {
		return *p.EnvPrefix
	}
	return strings.ToUpper(strings.ReplaceAll(p.Name, "-", "_")) + "_"
}

func (p *Project) dbPaths() []string {
	var out []string
	for _, d := range p.Databases {
		out = append(out, filepath.Join(p.dir(), d))
	}
	return out
}

func enabledProjects() []*Project {
	var out []*Project
	for _, p := range cfg.Projects {
		if p.Enabled {
			out = append(out, p)
		}
	}
	return out
}

// ---------------------------------------------------------------- 环境变量

// 项目收到的环境变量:去掉启动器自己的 PORT 和对象存储密钥,再加上前缀转换和项目自己的设置。
func (p *Project) environ() []string {
	var e []string
	for _, kv := range os.Environ() {
		name := kv
		if i := strings.IndexByte(kv, '='); i > 0 {
			name = kv[:i]
		}
		if name == "PORT" || strings.HasPrefix(name, "S3_") || strings.HasPrefix(name, "LITESTREAM_") || strings.HasPrefix(name, "AWS_") {
			continue
		}
		e = append(e, kv)
	}
	// PROJECTC_DATABASE_URL -> DATABASE_URL
	if pre := p.prefix(); pre != "" {
		for _, kv := range e {
			if i := strings.IndexByte(kv, '='); i > len(pre) && strings.HasPrefix(kv, pre) {
				e = append(e, kv[len(pre):])
			}
		}
	}
	for k, v := range p.Env {
		e = append(e, k+"="+expand(v))
	}
	return e
}

func s3Env() []string {
	return append(os.Environ(),
		"LITESTREAM_ACCESS_KEY_ID="+os.Getenv("S3_ACCESS_KEY_ID"),
		"LITESTREAM_SECRET_ACCESS_KEY="+os.Getenv("S3_SECRET_ACCESS_KEY"))
}

var globalRequired = map[string]int{
	"S3_ENDPOINT": 8, "S3_REGION": 2, "S3_BUCKET": 3, "S3_ACCESS_KEY_ID": 4, "S3_SECRET_ACCESS_KEY": 8,
}

func checkEnv() error {
	var missing []string
	for k, n := range globalRequired {
		if len(os.Getenv(k)) < n {
			missing = append(missing, k)
		}
	}
	for _, p := range enabledProjects() {
		for k, n := range p.RequireEnv {
			if len(os.Getenv(k)) < n {
				missing = append(missing, fmt.Sprintf("%s(项目 %s,至少 %d 位)", k, p.Name, n))
			}
		}
	}
	if len(missing) > 0 {
		sort.Strings(missing)
		return fmt.Errorf("缺少环境变量:%s", strings.Join(missing, "、"))
	}
	return nil
}

// ---------------------------------------------------------------- 配置检查(-check)

var nameRe = regexp.MustCompile(`^[a-z0-9][a-z0-9-]*$`)

func check() []string {
	var errs []string
	ports, routes, replicas := map[int]string{}, map[string]string{}, map[string]string{}
	if st, err := os.Stat(lsBin()); err != nil || st.Mode()&0o111 == 0 {
		errs = append(errs, "找不到 Litestream: "+lsBin())
	}
	for _, p := range enabledProjects() {
		if !nameRe.MatchString(p.Name) {
			errs = append(errs, fmt.Sprintf("项目名不合法(只能用小写字母、数字、-): %q", p.Name))
		}
		if p.Port < 1024 || p.Port > 65535 {
			errs = append(errs, fmt.Sprintf("%s: 端口 %d 不合法", p.Name, p.Port))
		}
		if o, dup := ports[p.Port]; dup {
			errs = append(errs, fmt.Sprintf("%s 与 %s 端口重复: %d", p.Name, o, p.Port))
		}
		ports[p.Port] = p.Name
		if st, err := os.Stat(p.binPath()); err != nil || st.Mode()&0o111 == 0 {
			errs = append(errs, fmt.Sprintf("%s: 找不到可执行文件 %s", p.Name, p.binPath()))
		}
		for _, r := range append([]string{p.Route}, p.Routes...) {
			if r == "" {
				continue
			}
			if !strings.HasPrefix(strings.TrimLeft(r, "=~"), "/") {
				errs = append(errs, fmt.Sprintf("%s: 路径 %q 必须以 /、=/ 或 ~/ 开头", p.Name, r))
			}
			if o, dup := routes[r]; dup {
				errs = append(errs, fmt.Sprintf("%s 与 %s 路径重复: %s", p.Name, o, r))
			}
			routes[r] = p.Name
		}
		if p.Route == "" {
			errs = append(errs, p.Name+": 必须设置 route")
		}
		for _, d := range append(append([]string{}, p.Dirs...), p.Databases...) {
			if filepath.IsAbs(d) || strings.Contains(d, "..") {
				errs = append(errs, fmt.Sprintf("%s: %q 必须是不含 .. 的相对路径", p.Name, d))
			}
		}
		for _, d := range p.Databases {
			key := p.Name + "/" + filepath.Base(d)
			if o, dup := replicas[key]; dup {
				errs = append(errs, fmt.Sprintf("%s 与 %s 的数据库文件名重复,备份路径会冲突: %s", p.Name, o, key))
			}
			replicas[key] = p.Name
		}
	}
	return errs
}

// ---------------------------------------------------------------- Litestream

func lsBin() string { return filepath.Join(root, "apps", "litestream", "litestream") }

func allDBs() []string {
	var out []string
	for _, p := range enabledProjects() {
		out = append(out, p.dbPaths()...)
	}
	return out
}

func existingDBs() int {
	n := 0
	for _, d := range allDBs() {
		if _, err := os.Stat(d); err == nil {
			n++
		}
	}
	return n
}

// 生成 Litestream 配置:每个数据库一个复制目标,放在 <前缀>/<项目名>/<文件名>。
// 访问密钥不写进文件,通过环境变量 LITESTREAM_ACCESS_KEY_ID / LITESTREAM_SECRET_ACCESS_KEY 传入。
func writeLitestreamConfig() (string, error) {
	var b strings.Builder
	b.WriteString("dbs:\n")
	prefix := strings.Trim(env("S3_PATH_PREFIX", "render-stack"), "/")
	for _, p := range enabledProjects() {
		for _, d := range p.Databases {
			fmt.Fprintf(&b, "  - path: %s\n    replica:\n      type: s3\n      bucket: %s\n      path: %s\n      endpoint: %s\n      region: %s\n      force-path-style: true\n      sign-payload: true\n",
				q(filepath.Join(p.dir(), d)), q(os.Getenv("S3_BUCKET")),
				q(prefix+"/"+p.Name+"/"+filepath.Base(d)), q(os.Getenv("S3_ENDPOINT")), q(os.Getenv("S3_REGION")))
		}
	}
	path := filepath.Join(runDir, "litestream.yml")
	if err := os.MkdirAll(runDir, 0o700); err != nil {
		return "", err
	}
	return path, os.WriteFile(path, []byte(b.String()), 0o600)
}

// 启动前恢复所有数据库。有备份却恢复失败时返回错误,调用者必须停止启动。
func restoreAll(cfgPath string) error {
	for _, db := range allDBs() {
		if err := os.MkdirAll(filepath.Dir(db), 0o755); err != nil {
			return err
		}
		var last error
		for attempt := 1; attempt <= cfg.RestoreRetries; attempt++ {
			ctx, cancel := context.WithTimeout(context.Background(), 10*time.Minute)
			cmd := exec.CommandContext(ctx, lsBin(), "restore", "-config", cfgPath, "-if-db-not-exists", "-if-replica-exists", db)
			cmd.Env = s3Env()
			cmd.Stdout, cmd.Stderr = os.Stdout, os.Stderr
			last = cmd.Run()
			cancel()
			if last == nil {
				break
			}
			log.Printf("[restore] 恢复 %s 失败(第 %d/%d 次): %v", db, attempt, cfg.RestoreRetries, last)
			if attempt < cfg.RestoreRetries {
				time.Sleep(time.Duration(cfg.RestoreRetryDelaySeconds) * time.Second)
			}
		}
		if last != nil {
			return fmt.Errorf("无法从对象存储恢复 %s。为避免用空数据覆盖备份,已停止启动: %w", db, last)
		}
		if st, err := os.Stat(db); err == nil {
			log.Printf("[restore] %s 就绪(%d 字节)", db, st.Size())
		} else {
			log.Printf("[restore] %s 在对象存储里还没有备份,将以空数据启动", db)
		}
	}
	return nil
}

// 监管 Litestream:异常退出就重启;发现新出现的数据库文件也重启一次,让它纳入复制。
func superviseLitestream(cfgPath string) {
	if len(allDBs()) == 0 {
		return
	}
	for !isShuttingDown() {
		seen := existingDBs()
		cmd := exec.Command(lsBin(), "replicate", "-config", cfgPath)
		cmd.Env = s3Env()
		cmd.Stdout, cmd.Stderr = os.Stdout, os.Stderr
		cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
		if err := cmd.Start(); err != nil {
			log.Printf("[litestream] 启动失败: %v", err)
			time.Sleep(5 * time.Second)
			continue
		}
		mu.Lock()
		lsCmd = cmd
		mu.Unlock()
		log.Printf("[litestream] 开始复制 %d 个数据库", seen)
		done := make(chan error, 1)
		go func() { done <- cmd.Wait() }()
		tick := time.NewTicker(10 * time.Second)
	loop:
		for {
			select {
			case err := <-done:
				log.Printf("[litestream] 进程退出: %v", err)
				break loop
			case <-tick.C:
				if existingDBs() > seen {
					log.Printf("[litestream] 发现新的数据库文件,重启复制进程")
					cmd.Process.Signal(syscall.SIGTERM)
				}
			}
		}
		tick.Stop()
		if !isShuttingDown() {
			time.Sleep(3 * time.Second)
		}
	}
}

// ---------------------------------------------------------------- 启动和停止项目

func isShuttingDown() bool {
	mu.Lock()
	defer mu.Unlock()
	return shuttingDown
}

func startProject(p *Project) error {
	for _, d := range append([]string{"."}, p.Dirs...) {
		if err := os.MkdirAll(filepath.Join(p.dir(), d), 0o755); err != nil {
			return err
		}
	}
	var args []string
	for _, a := range p.Args {
		args = append(args, expand(a))
	}
	cmd := exec.Command(p.binPath(), args...)
	cmd.Dir = p.dir()
	cmd.Env = p.environ()
	cmd.Stdout, cmd.Stderr = os.Stdout, os.Stderr
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	if err := cmd.Start(); err != nil {
		return fmt.Errorf("启动 %s 失败: %w", p.Name, err)
	}
	pr := &proc{p: p, cmd: cmd, done: make(chan struct{})}
	mu.Lock()
	procs = append(procs, pr)
	mu.Unlock()
	log.Printf("[launcher] 启动 %s (pid %d)", p.Name, cmd.Process.Pid)
	go func() {
		err := cmd.Wait()
		close(pr.done)
		if !isShuttingDown() {
			log.Printf("[launcher] %s 意外退出: %v", p.Name, err)
			exitCh <- p.Name
		}
	}()
	deadline := time.Now().Add(time.Duration(cfg.StartTimeoutSeconds) * time.Second)
	addr := "127.0.0.1:" + strconv.Itoa(p.Port)
	for time.Now().Before(deadline) {
		select {
		case <-pr.done:
			return fmt.Errorf("%s 启动后立即退出,请看上面的日志", p.Name)
		default:
		}
		if c, err := net.DialTimeout("tcp", addr, time.Second); err == nil {
			c.Close()
			return nil
		}
		time.Sleep(200 * time.Millisecond)
	}
	return fmt.Errorf("%s 在 %d 秒内没有开始监听 %s", p.Name, cfg.StartTimeoutSeconds, addr)
}

var shutdownOnce sync.Once

// 退出流程:先停项目,再让 Litestream 做最后一次同步。总时长控制在 30 秒内。
func shutdown(code int) {
	shutdownOnce.Do(func() {
		mu.Lock()
		shuttingDown = true
		list := append([]*proc{}, procs...)
		ls := lsCmd
		mu.Unlock()
		for i := len(list) - 1; i >= 0; i-- {
			pr := list[i]
			syscall.Kill(-pr.cmd.Process.Pid, syscall.SIGTERM)
			select {
			case <-pr.done:
			case <-time.After(8 * time.Second):
				syscall.Kill(-pr.cmd.Process.Pid, syscall.SIGKILL)
			}
		}
		if ls != nil && ls.Process != nil {
			log.Printf("[launcher] 通知 Litestream 做最后一次同步")
			ls.Process.Signal(syscall.SIGTERM)
			deadline := time.After(15 * time.Second)
			for {
				if err := ls.Process.Signal(syscall.Signal(0)); err != nil {
					break
				}
				select {
				case <-deadline:
					ls.Process.Kill()
					goto out
				case <-time.After(300 * time.Millisecond):
				}
			}
		}
	out:
		log.Printf("[launcher] 退出(代码 %d)", code)
		os.Exit(code)
	})
}

// ---------------------------------------------------------------- 路由

type entry struct {
	route string
	p     *Project
}

func routeMatch(route, path string) bool {
	if strings.HasPrefix(route, "=") {
		return path == route[1:]
	}
	if strings.HasPrefix(route, "~") {
		return strings.HasPrefix(path, route[1:])
	}
	if route == "/" {
		return true
	}
	base := strings.TrimSuffix(route, "/")
	return path == base || strings.HasPrefix(path, base+"/")
}

// 精确匹配最优先,其次路径越长越优先,"/" 兜底。
func buildEntries() []entry {
	var es []entry
	for _, p := range enabledProjects() {
		for _, r := range append([]string{p.Route}, p.Routes...) {
			if r != "" {
				es = append(es, entry{r, p})
			}
		}
	}
	sort.SliceStable(es, func(i, j int) bool {
		ei, ej := strings.HasPrefix(es[i].route, "="), strings.HasPrefix(es[j].route, "=")
		if ei != ej {
			return ei
		}
		return len(es[i].route) > len(es[j].route)
	})
	return es
}

func handler() http.Handler {
	entries := buildEntries()
	proxies := map[*Project]*httputil.ReverseProxy{}
	for _, p := range enabledProjects() {
		rp := httputil.NewSingleHostReverseProxy(&url.URL{Scheme: "http", Host: "127.0.0.1:" + strconv.Itoa(p.Port)})
		rp.FlushInterval = -1
		proxies[p] = rp
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// 健康检查:启动器自己回答。在 Render 的 Health Check Path 里填 /__health。
		if r.URL.Path == "/__health" {
			w.Header().Set("Cache-Control", "no-store")
			fmt.Fprintln(w, "ok")
			return
		}
		for _, e := range entries {
			if !routeMatch(e.route, r.URL.Path) {
				continue
			}
			if e.p.StripPrefix && e.route == e.p.Route && e.route != "/" && !strings.HasPrefix(e.route, "=") && !strings.HasPrefix(e.route, "~") {
				base := strings.TrimSuffix(e.route, "/")
				if r.URL.Path == base {
					http.Redirect(w, r, base+"/", http.StatusTemporaryRedirect)
					return
				}
				r.URL.Path = strings.TrimPrefix(r.URL.Path, base)
				r.URL.RawPath = ""
			}
			proxies[e.p].ServeHTTP(w, r)
			return
		}
		http.NotFound(w, r)
	})
}

// ---------------------------------------------------------------- 主流程

func main() {
	root = env("APP_ROOT", "/app")
	dataDir = env("DATA_DIR", filepath.Join(root, "data"))
	runDir = env("RUN_DIR", filepath.Join(os.TempDir(), "launcher"))
	raw, err := os.ReadFile(filepath.Join(root, "config", "projects.json"))
	must(err)
	must(json.Unmarshal(raw, &cfg))
	if cfg.RestoreRetries <= 0 {
		cfg.RestoreRetries = 5
	}
	if cfg.RestoreRetryDelaySeconds <= 0 {
		cfg.RestoreRetryDelaySeconds = 5
	}
	if cfg.StartTimeoutSeconds <= 0 {
		cfg.StartTimeoutSeconds = 90
	}

	// 构建镜像时运行:launcher -check
	if len(os.Args) > 1 && os.Args[1] == "-check" {
		if errs := check(); len(errs) > 0 {
			for _, e := range errs {
				fmt.Fprintln(os.Stderr, "配置错误:", e)
			}
			os.Exit(1)
		}
		fmt.Println("配置检查通过")
		return
	}

	log.SetPrefix("")
	if errs := check(); len(errs) > 0 {
		for _, e := range errs {
			log.Printf("配置错误: %s", e)
		}
		os.Exit(1)
	}
	if err := checkEnv(); err != nil {
		log.Printf("%v", err)
		time.Sleep(10 * time.Second) // 避免平台立刻重启造成空转
		os.Exit(1)
	}
	must(os.MkdirAll(dataDir, 0o755))

	// 1. 先恢复数据库。失败就不启动任何项目。
	lsCfg, err := writeLitestreamConfig()
	must(err)
	if err := restoreAll(lsCfg); err != nil {
		log.Printf("[restore] %v", err)
		time.Sleep(20 * time.Second) // 避免平台立刻重启造成空转
		os.Exit(1)
	}

	// 2. 启动项目
	for _, p := range enabledProjects() {
		if err := startProject(p); err != nil {
			log.Printf("[launcher] %v", err)
			shutdown(1)
		}
	}

	// 3. 等数据库文件出现后启动 Litestream(没出现也会启动,出现后自动重启一次)
	for deadline := time.Now().Add(60 * time.Second); time.Now().Before(deadline) && existingDBs() < len(allDBs()); {
		time.Sleep(time.Second)
	}
	go superviseLitestream(lsCfg)

	// 4. 对外服务
	port := env("PORT", cfg.ListenDefault)
	srv := &http.Server{Addr: "0.0.0.0:" + port, Handler: handler(), ReadHeaderTimeout: 15 * time.Second}
	go func() {
		log.Printf("[launcher] 就绪,监听 0.0.0.0:%s", port)
		log.Printf("[launcher] 健康检查路径: /__health")
		if err := srv.ListenAndServe(); err != nil && err != http.ErrServerClosed {
			log.Printf("[launcher] HTTP 服务出错: %v", err)
			shutdown(1)
		}
	}()

	sig := make(chan os.Signal, 1)
	signal.Notify(sig, syscall.SIGTERM, syscall.SIGINT)
	select {
	case s := <-sig:
		log.Printf("[launcher] 收到 %v,开始收尾", s)
		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		srv.Shutdown(ctx)
		cancel()
		shutdown(0)
	case name := <-exitCh:
		log.Printf("[launcher] 项目 %s 退出,整体重启", name)
		shutdown(1)
	}
}
