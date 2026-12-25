package pluginstorage

import (
	"errors"
	"path/filepath"
	"strings"
)

// 联通云盘拒绝包含心形符号的名称，秒传和普通分片分别返回 1009 与 HTTP 500。
// 按提供者兼容所有 storage-wopan 版本，保留旧任务的源文件名。
var quickNameV1 = strings.NewReplacer("♥\uFE0E", "", "♥\uFE0F", "", "♥", "")

func (f *files) UploadName(name string) (string, error) {
	d := f.driver
	if !strings.ContainsRune(name, '♥') || d == nil || d.installation.PluginID != quickPluginV1 ||
		d.definition.ID+":root" != quickRootV1 {
		return name, nil
	}
	// A heart at either end may leave whitespace that the destination rejects.
	target := strings.TrimSpace(quickNameV1.Replace(name))
	if strings.Trim(strings.TrimSuffix(target, filepath.Ext(target)), ". ") == "" ||
		strings.ContainsAny(name, "/\\\x00\r\n") {
		return "", errors.New("去掉目标网盘不支持的心形符号后文件名无效，请先重命名")
	}
	return target, nil
}
