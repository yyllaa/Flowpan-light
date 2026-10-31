package vfs

type MountHandle struct {
	Unmount func() error
	Wait    func()
}
