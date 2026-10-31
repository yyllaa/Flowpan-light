package service

import (
	"errors"
	"sync"
)

// Freeze new mutations before replacing a mount. Never abandon staged uploads.
// Reads may continue until the normal (non-lazy, non-forced) unmount succeeds.
func (v *FuseVolume) PrepareRemount() (func(), error) {
	if !v.uploadMu.TryLock() {
		return nil, errors.New("FUSE 上传正在运行，请完成后再应用配置")
	}
	defer v.uploadMu.Unlock()
	if !v.syncMu.TryLock() {
		return nil, errors.New("FUSE 操作正在运行，请稍后再应用配置")
	}
	defer v.syncMu.Unlock()
	v.mu.RLock()
	busy := len(v.pending) != 0 || len(v.activeStages) != 0
	v.mu.RUnlock()
	if busy || v.remounting {
		return nil, errors.New("FUSE 存在待提交文件，请处理后再应用配置")
	}
	v.remounting = true
	var once sync.Once
	return func() {
		once.Do(func() {
			v.syncMu.Lock()
			v.remounting = false
			v.syncMu.Unlock()
		})
	}, nil
}
