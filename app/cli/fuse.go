package cli

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"os"
	"os/signal"
	"path/filepath"
	"syscall"
	"time"

	"flowpan/app/service"
	"flowpan/app/vfs"
)

func runFuse(args []string) int {
	flags := flag.NewFlagSet("fuse", flag.ContinueOnError)
	home := flags.String("home", "", "配置目录")
	config := flags.String("config", "", "独立 FUSE JSON 配置文件")
	syncOnly := flags.Bool("sync-only", false, "仅建立或同步 FUSE 元数据索引")
	if err := flags.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return 0
		}
		return fail(err)
	}
	f, err := service.New(*home)
	if err != nil {
		return fail(err)
	}
	if *config == "" {
		*config = filepath.Join(f.Paths().ConfigDir, "fuse.json")
	}
	cfg, err := service.LoadFuseConfig(*config)
	if err != nil {
		return fail(err)
	}
	v, err := f.NewFuseVolume(cfg)
	if err != nil {
		return fail(err)
	}
	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer cancel()
	initCtx, initCancel := context.WithTimeout(ctx, 10*time.Minute)
	err = v.Initialize(initCtx)
	initCancel()
	if err != nil {
		return fail(err)
	}
	if *syncOnly {
		syncCtx, syncCancel := context.WithTimeout(ctx, 10*time.Minute)
		defer syncCancel()
		if err := v.Sync(syncCtx); err != nil {
			return fail(err)
		}
		fmt.Println("FUSE 元数据同步完成")
		return 0
	}
	mount, err := vfs.Mount(ctx, cfg.Mountpoint, v, cfg.AllowOther)
	if err != nil {
		return fail(err)
	}
	defer mount.Unmount()
	fmt.Printf("FUSE 已挂载: %s -> %s（只读）\n", cfg.PanPath, cfg.Mountpoint)
	fmt.Println("FUSE 不独立轮询事件；自动跟随项目事件增量请使用 serve 同进程挂载。")
	mount.Wait()
	return 0
}
