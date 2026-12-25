package pluginstorage

import (
	"context"
	"crypto/md5"
	"crypto/sha1"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"hash"
	"io"
	"os"

	"flowpan/app/guangya"
	"flowpan/app/pluginapi"
)

func uploadHash(ctx context.Context, file *os.File, input *pluginapi.StorageUpload, algorithm string) error {
	var hasGCID, hasCID bool
	for _, h := range input.Hashes {
		hasGCID = hasGCID || h.Algorithm == guangya.HashAlgorithmGCID
		hasCID = hasCID || h.Algorithm == guangya.HashAlgorithmCID
		if h.Algorithm == algorithm && algorithm != guangya.HashAlgorithmGCID {
			return fmt.Errorf("网盘重复请求文件哈希")
		}
	}
	if algorithm == guangya.HashAlgorithmGCID {
		if hasGCID && hasCID {
			return fmt.Errorf("网盘重复请求文件哈希")
		}
		r := &uploadHashReader{ctx: ctx, Reader: io.NewSectionReader(file, 0, input.Size)}
		gcid, cid, err := guangya.PCUploadHashes(r, input.Size)
		if err != nil {
			return err
		}
		if !hasGCID {
			input.Hashes = append(input.Hashes, pluginapi.StorageHash{Algorithm: guangya.HashAlgorithmGCID, Value: gcid})
		}
		if !hasCID {
			input.Hashes = append(input.Hashes, pluginapi.StorageHash{Algorithm: guangya.HashAlgorithmCID, Value: cid})
		}
		return nil
	}
	var h hash.Hash
	switch algorithm {
	case "sha256":
		h = sha256.New()
	case "sha1":
		h = sha1.New()
	case "md5":
		h = md5.New()
	default:
		return fmt.Errorf("网盘上传哈希算法无效")
	}
	r := io.NewSectionReader(file, 0, input.Size)
	buf := make([]byte, 1<<20)
	for {
		if err := ctx.Err(); err != nil {
			return err
		}
		n, err := r.Read(buf)
		if n > 0 {
			_, _ = h.Write(buf[:n])
		}
		if err == io.EOF {
			break
		}
		if err != nil {
			return err
		}
	}
	input.Hashes = append(input.Hashes, pluginapi.StorageHash{Algorithm: algorithm, Value: hex.EncodeToString(h.Sum(nil))})
	return nil
}

type uploadHashReader struct {
	ctx context.Context
	io.Reader
}

func (r *uploadHashReader) Read(p []byte) (int, error) {
	if err := r.ctx.Err(); err != nil {
		return 0, err
	}
	return r.Reader.Read(p)
}
