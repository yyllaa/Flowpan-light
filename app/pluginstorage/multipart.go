package pluginstorage

import (
	"bytes"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"os"
	"strings"

	"flowpan/app/pluginapi"
)

func uploadBody(file *os.File, p *pluginapi.StorageHTTPRequest, total int64, report func(int64, int64)) (io.Reader, int64, string, error) {
	if p.ControlBody != nil {
		if p.Method != "POST" || p.Offset != 0 || p.Length != 0 || p.Multipart != nil || len(*p.ControlBody) > 512<<10 {
			return nil, 0, "", fmt.Errorf("网盘上传控制请求无效")
		}
		return strings.NewReader(*p.ControlBody), int64(len(*p.ControlBody)), "", nil
	}
	if p.Length == 0 && p.Multipart == nil {
		return http.NoBody, 0, "", nil
	}
	slice := &progressReader{Reader: io.NewSectionReader(file, p.Offset, p.Length), done: p.Offset, total: total, report: report}
	if p.Multipart == nil {
		return slice, p.Length, "", nil
	}
	m := p.Multipart
	if p.Method != "POST" || m.FileField == "" || len(m.FileField) > 128 || m.FileName == "" || len(m.FileName) > 1024 || len(m.Fields) > 64 || strings.ContainsAny(m.FileField+m.FileName, "\r\n\x00") {
		return nil, 0, "", fmt.Errorf("网盘上传表单无效")
	}
	var b bytes.Buffer
	mw := multipart.NewWriter(&b)
	size := 0
	for _, field := range m.Fields {
		size += len(field.Name) + len(field.Value)
		if field.Name == "" || field.Name == m.FileField || len(field.Name) > 128 || size > 65536 || strings.ContainsAny(field.Name, "\r\n\x00") {
			return nil, 0, "", fmt.Errorf("网盘上传表单无效")
		}
		if err := mw.WriteField(field.Name, field.Value); err != nil {
			return nil, 0, "", err
		}
	}
	if _, err := mw.CreateFormFile(m.FileField, m.FileName); err != nil {
		return nil, 0, "", err
	}
	prefix := append([]byte(nil), b.Bytes()...)
	b.Reset()
	if err := mw.Close(); err != nil {
		return nil, 0, "", err
	}
	suffix := append([]byte(nil), b.Bytes()...)
	return io.MultiReader(bytes.NewReader(prefix), slice, bytes.NewReader(suffix)), int64(len(prefix)) + p.Length + int64(len(suffix)), mw.FormDataContentType(), nil
}
