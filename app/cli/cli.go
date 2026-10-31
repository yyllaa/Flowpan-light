package cli

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"time"

	"flowpan/app/core"
	"flowpan/app/p115"
	"flowpan/app/server"
	"flowpan/app/service"
	"flowpan/app/version"
)

func Run(args []string) int {
	if len(args) == 0 {
		printUsage()
		return 1
	}
	switch args[0] {
	case "version":
		return runVersion(args[1:])
	case "doctor-sqlite":
		return runDoctorSQLite()
	case "devices":
		return runDevices()
	case "login":
		return runLogin(args[1:])
	case "openapi":
		return runOpenAPI(args[1:])
	case "show":
		return runShow(args[1:])
	case "ls":
		return runList(args[1:])
	case "walk":
		return runWalk(args[1:])
	case "fuse":
		return runFuse(args[1:])
	case "serve":
		return runServe(args[1:])
	default:
		printUsage()
		return 1
	}
}

func runDoctorSQLite() int {
	dir, err := os.MkdirTemp("", "flowpan-sqlite-doctor-*")
	if err != nil {
		return fail(err)
	}
	defer func() { _ = os.RemoveAll(dir) }()

	db, err := core.OpenSQLiteDB(filepath.Join(dir, "doctor.db"), core.SQLiteBusyFastMS)
	if err != nil {
		return fail(err)
	}
	defer func() { _ = db.Close() }()

	if _, err := db.Exec(`CREATE TABLE IF NOT EXISTS doctor (id INTEGER PRIMARY KEY, value TEXT NOT NULL)`); err != nil {
		return fail(err)
	}
	if _, err := db.Exec(`INSERT INTO doctor(value) VALUES (?)`, "ok"); err != nil {
		return fail(err)
	}
	var count int
	if err := db.QueryRow(`SELECT COUNT(*) FROM doctor`).Scan(&count); err != nil {
		return fail(err)
	}
	if count != 1 {
		return fail(fmt.Errorf("sqlite doctor unexpected count=%d", count))
	}
	fmt.Println("ok")
	return 0
}

func runVersion(args []string) int {
	fs := flag.NewFlagSet("version", flag.ContinueOnError)
	asJSON := fs.Bool("json", false, "以 JSON 输出版本信息")
	if err := fs.Parse(args); err != nil {
		return fail(err)
	}
	info := version.Current()
	if *asJSON {
		if err := json.NewEncoder(os.Stdout).Encode(info); err != nil {
			return fail(err)
		}
		return 0
	}
	fmt.Println(info.Version)
	return 0
}

func runDevices() int {
	flowpan, err := service.New("")
	if err != nil {
		return fail(err)
	}
	current := flowpan.Config().Device
	var codes []string
	for code := range flowpan.AvailableDevices() {
		codes = append(codes, code)
	}
	sort.Strings(codes)
	for _, code := range codes {
		suffix := ""
		if code == current {
			suffix = "  [当前]"
		}
		fmt.Printf("%-12s %s%s\n", code, flowpan.AvailableDevices()[code], suffix)
	}
	return 0
}

func runLogin(args []string) int {
	fs := flag.NewFlagSet("login", flag.ContinueOnError)
	device := fs.String("device", "", "登录设备代码")
	openAppID := fs.Int64("open-app-id", 0, "登录后顺手完成 OpenAPI 授权")
	browser := fs.Bool("browser", false, "使用浏览器打开二维码")
	home := fs.String("home", "", "配置目录")
	if err := fs.Parse(args); err != nil {
		return fail(err)
	}
	flowpan, err := service.New(*home)
	if err != nil {
		return fail(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Minute)
	defer cancel()
	result, err := flowpan.Login(ctx, *device, *browser, *openAppID, printStatus)
	if err != nil {
		return fail(err)
	}
	fmt.Println(result.Message)
	fmt.Printf("设备: %s (%s)\n", result.Device, result.DeviceName)
	fmt.Printf("用户 ID: %d\n", result.UserID)
	fmt.Printf("Cookies: %s\n", result.CookiesPath)
	if result.OpenAuth != nil {
		fmt.Printf("OpenAPI: %s (AppID=%d)\n", result.OpenAuth.Message, result.OpenAuth.AppID)
	}
	return 0
}

func runOpenAPI(args []string) int {
	fs := flag.NewFlagSet("openapi", flag.ContinueOnError)
	appID := fs.Int64("app-id", 0, "OpenAPI 的 AppID")
	browser := fs.Bool("browser", false, "使用浏览器打开二维码")
	home := fs.String("home", "", "配置目录")
	if err := fs.Parse(args); err != nil {
		return fail(err)
	}
	flowpan, err := service.New(*home)
	if err != nil {
		return fail(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Minute)
	defer cancel()
	result, err := flowpan.AuthorizeOpen(ctx, *appID, *browser, printStatus)
	if err != nil {
		return fail(err)
	}
	fmt.Printf("%s (AppID=%d)\n", result.Message, result.AppID)
	return 0
}

func runShow(args []string) int {
	fs := flag.NewFlagSet("show", flag.ContinueOnError)
	useOpen := fs.Bool("open", false, "使用 OpenAPI")
	home := fs.String("home", "", "配置目录")
	if err := fs.Parse(args); err != nil {
		return fail(err)
	}
	target := "/"
	if fs.NArg() > 0 {
		target = fs.Arg(0)
	}
	flowpan, err := service.New(*home)
	if err != nil {
		return fail(err)
	}
	entry, err := flowpan.Show(context.Background(), target, *useOpen)
	if err != nil {
		return fail(err)
	}
	fmt.Println(renderShow(entry))
	return 0
}

func runList(args []string) int {
	fs := flag.NewFlagSet("ls", flag.ContinueOnError)
	useOpen := fs.Bool("open", false, "使用 OpenAPI")
	limit := fs.Int("limit", 0, "最多显示多少条")
	home := fs.String("home", "", "配置目录")
	if err := fs.Parse(args); err != nil {
		return fail(err)
	}
	target := "/"
	if fs.NArg() > 0 {
		target = fs.Arg(0)
	}
	flowpan, err := service.New(*home)
	if err != nil {
		return fail(err)
	}
	items, err := flowpan.List(context.Background(), target, *useOpen)
	if err != nil {
		return fail(err)
	}
	for index, item := range items {
		if *limit > 0 && index >= *limit {
			break
		}
		fmt.Println(renderEntry(item))
	}
	return 0
}

func runWalk(args []string) int {
	fs := flag.NewFlagSet("walk", flag.ContinueOnError)
	useOpen := fs.Bool("open", false, "使用 OpenAPI")
	limit := fs.Int("limit", 0, "最多显示多少条")
	maxDepth := fs.Int("max-depth", 2, "最大遍历深度，-1 表示不限制")
	home := fs.String("home", "", "配置目录")
	if err := fs.Parse(args); err != nil {
		return fail(err)
	}
	target := "/"
	if fs.NArg() > 0 {
		target = fs.Arg(0)
	}
	flowpan, err := service.New(*home)
	if err != nil {
		return fail(err)
	}
	count := 0
	err = flowpan.Walk(context.Background(), target, *useOpen, *maxDepth, func(item p115.Entry) bool {
		if *limit > 0 && count >= *limit {
			return false
		}
		fmt.Println(renderEntry(item))
		count++
		return true
	})
	if err != nil {
		return fail(err)
	}
	return 0
}

func runServe(args []string) int {
	fs := flag.NewFlagSet("serve", flag.ContinueOnError)
	addr := fs.String("addr", ":8080", "监听地址")
	home := fs.String("home", "", "配置目录")
	webDir := fs.String("web-dir", "", "前端静态文件目录")
	if err := fs.Parse(args); err != nil {
		return fail(err)
	}
	if *webDir != "" {
		if err := os.Setenv("FLOWPAN_WEB_DIR", *webDir); err != nil {
			return fail(err)
		}
	}
	if err := server.Serve(*addr, *home); err != nil {
		return fail(err)
	}
	return 0
}

func renderShow(entry p115.Entry) string {
	kind := "文件"
	if entry.IsDir {
		kind = "目录"
	}
	pickcode := entry.Pickcode
	if pickcode == "" {
		pickcode = "-"
	}
	sha1 := entry.SHA1
	if sha1 == "" {
		sha1 = "-"
	}
	return fmt.Sprintf(
		"类型: %s\n路径: %s\n名称: %s\nid: %d\n父目录 id: %d\npickcode: %s\n大小: %d\nsha1: %s",
		kind,
		displayPath(entry.Path),
		entry.Name,
		entry.ID,
		entry.ParentID,
		pickcode,
		entry.Size,
		sha1,
	)
}

func renderEntry(entry p115.Entry) string {
	kind := "文件"
	if entry.IsDir {
		kind = "目录"
	}
	sizeText := ""
	if !entry.IsDir {
		sizeText = fmt.Sprintf(", 大小=%d", entry.Size)
	}
	pickcodeText := ""
	if entry.Pickcode != "" {
		pickcodeText = fmt.Sprintf(", pickcode=%s", entry.Pickcode)
	}
	return fmt.Sprintf("[%s] %s (id=%d%s%s)", kind, displayPath(entry.Path), entry.ID, pickcodeText, sizeText)
}

func displayPath(target string) string {
	if target == "" {
		return "/"
	}
	if target[0] == '/' {
		return target
	}
	return "/" + target
}

func printUsage() {
	fmt.Println("用法: flowpan <devices|login|openapi|show|ls|walk|fuse|serve> [参数]")
}

func printStatus(text string) {
	fmt.Println(text)
}

func fail(err error) int {
	fmt.Fprintln(os.Stderr, "操作失败：", err)
	return 1
}
