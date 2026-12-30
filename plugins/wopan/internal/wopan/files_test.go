package wopan

import "testing"

func TestListingParentIDPrecision(t *testing.T) {
	c := New(Config{})
	raw := []byte(`{"parentDirectoryId":9007199254740993,"files":[{"id":"1","parentId":9007199254740993,"type":1}]}`)
	if _, _, err := c.parseFiles(raw, "9007199254740993"); err != nil {
		t.Fatal(err)
	}
	if _, _, err := c.parseFiles(raw, "9007199254740992"); err == nil {
		t.Fatal("accepted a listing for a different parent")
	}
}

// 两种通道的文件字段不一样：dispatcher 给 size(数字)，pc 给 fileSize(字符串)
func TestParseFilesBothShapes(t *testing.T) {
	c := New(Config{})

	pc := []byte(`{"files":[
	 {"id":"1","fid":"F1","name":"a.mp3","fileSize":"11372307","type":1,"createTime":"20260313205110","fileType":"3","spaceType":"0"}
	],"hasNext":true}`)
	got, hasNext, err := c.parseFiles(pc, "0")
	if err != nil {
		t.Fatal(err)
	}
	if !hasNext || len(got) != 1 {
		t.Fatalf("pc: hasNext=%v n=%d", hasNext, len(got))
	}
	if got[0].Size != 11372307 || got[0].IsDir || got[0].Name != "a.mp3" {
		t.Fatalf("pc 解析错: %+v", got[0])
	}

	dispatcher := []byte(`{"files":[
	 {"id":"2","fid":"","name":"dirA","type":0,"size":0,"createTime":"20260101000000","fileVersion":7}
	]}`)
	got2, _, err := c.parseFiles(dispatcher, "0")
	if err != nil {
		t.Fatal(err)
	}
	if len(got2) != 1 || !got2[0].IsDir || got2[0].Name != "dirA" || got2[0].FileVersion != "7" {
		t.Fatalf("dispatcher 解析错: %+v", got2)
	}
	if got2[0].ModTime != "20260101000000" {
		t.Fatalf("createTime 未回填: %+v", got2[0])
	}

	mixed := []byte(`{"files":[
	  {"name":"movie.mkv","size":"","fileSize":"9007199254740993","type":1},
	  {"name":"empty.mkv","size":0,"type":1},
	  {"name":"unknown.mkv","type":1}
	]}`)
	items, _, err := c.parseFiles(mixed, "0")
	if err != nil || len(items) != 3 || items[0].Size != 9007199254740993 || items[1].Size != 0 || items[2].Size != -1 {
		t.Fatalf("媒体大小解析错: %+v %v", items, err)
	}
}
