package service

import "flowpan/app/vfs"

// CacheReport never initializes cloud clients or scans directories. Metadata
// comes from the same in-memory snapshot that serves FUSE directory lookups.
func (v *FuseVolume) CacheReport() vfs.CacheReport {
	if v.reader == nil || v.accountChanged() {
		return vfs.CacheReport{Files: []vfs.CacheFile{}}
	}
	return v.reader.CacheReport(v.Get)
}
