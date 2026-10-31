package service

import (
	"bytes"
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/sha1"
	"encoding/base64"
	"encoding/binary"
	"encoding/hex"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"flowpan/app/core"
)

func TestInteractionAllowedRequiresWhitelist(t *testing.T) {
	flowpan := &Flowpan{
		config: core.Config{
			InteractionTelegramAllowed: "12345, 67890",
			InteractionWeComAllowed:    "zhangsan\nlisi",
		},
	}
	if !flowpan.interactionAllowed(InteractionInboundMessage{Channel: "telegram", Sender: "12345"}) {
		t.Fatal("telegram sender should be allowed")
	}
	if !flowpan.interactionAllowed(InteractionInboundMessage{Channel: "telegram", ChatID: "67890"}) {
		t.Fatal("telegram chat should be allowed")
	}
	if !flowpan.interactionAllowed(InteractionInboundMessage{Channel: "wecom", Sender: "lisi"}) {
		t.Fatal("wecom sender should be allowed")
	}
	if flowpan.interactionAllowed(InteractionInboundMessage{Channel: "telegram", Sender: "99999"}) {
		t.Fatal("unknown telegram sender should be rejected")
	}
	if flowpan.interactionAllowed(InteractionInboundMessage{Channel: "wecom", Sender: "wangwu"}) {
		t.Fatal("unknown wecom sender should be rejected")
	}
}

func TestInteractionAllowedEmptyWhitelistAllowsAll(t *testing.T) {
	flowpan := &Flowpan{config: core.Config{}}
	if !flowpan.interactionAllowed(InteractionInboundMessage{Channel: "telegram", Sender: "99999"}) {
		t.Fatal("empty telegram whitelist should allow all")
	}
	if !flowpan.interactionAllowed(InteractionInboundMessage{Channel: "wecom", Sender: "wangwu"}) {
		t.Fatal("empty wecom whitelist should allow all")
	}
}

func TestInteractionCallbackURLUsesSavedBaseURL(t *testing.T) {
	flowpan := &Flowpan{config: core.Config{InteractionCallbackBaseURL: "https://flowpan.example.com/"}}
	got := flowpan.InteractionConfig("http://192.168.1.2:8088")
	if got.Callback.BaseURL != "https://flowpan.example.com" {
		t.Fatalf("BaseURL = %q", got.Callback.BaseURL)
	}
	want := "https://flowpan.example.com/api/interaction/wecom/callback"
	if got.Callback.WeComURL != want {
		t.Fatalf("WeComURL = %q, want %q", got.Callback.WeComURL, want)
	}
}

func TestInteractionCallbackURLUsesExampleWhenUnset(t *testing.T) {
	flowpan := &Flowpan{config: core.Config{}}
	got := flowpan.InteractionConfig("http://192.168.1.2:8088")
	if got.Callback.BaseURL != "" {
		t.Fatalf("BaseURL = %q", got.Callback.BaseURL)
	}
	if got.Callback.WeComURL != wecomCallbackExample {
		t.Fatalf("WeComURL = %q, want %q", got.Callback.WeComURL, wecomCallbackExample)
	}
}

func TestNormalizeInteractionCallbackBaseURLStripsCallbackPath(t *testing.T) {
	got, err := normalizeInteractionCallbackBaseURL("https://flowpan.example.com/api/interaction/wecom/callback?x=1")
	if err != nil {
		t.Fatal(err)
	}
	if got != "https://flowpan.example.com" {
		t.Fatalf("base url = %q", got)
	}
	if _, err := normalizeInteractionCallbackBaseURL("ftp://flowpan.example.com"); err == nil {
		t.Fatal("expected invalid callback base url to fail")
	}
}

func TestInteractionTargetBindsOrganizeSourcePath(t *testing.T) {
	flowpan := &Flowpan{config: core.Config{
		OrganizeSourcePath: "/Flowpan/整理目录",
	}}
	got := flowpan.InteractionConfig("")
	if got.Workflow.TransferTargetPath != "/Flowpan/整理目录" {
		t.Fatalf("target path = %q", got.Workflow.TransferTargetPath)
	}
}

func TestWeComSignatureOK(t *testing.T) {
	token := "token"
	timestamp := "123456"
	nonce := "nonce"
	encrypted := "encrypted"
	parts := []string{encrypted, nonce, timestamp, token}
	slices.Sort(parts)
	sum := sha1.Sum([]byte(parts[0] + parts[1] + parts[2] + parts[3]))
	want := hex.EncodeToString(sum[:])
	if !wecomSignatureOK(token, timestamp, nonce, encrypted, want) {
		t.Fatal("signature should match")
	}
	if wecomSignatureOK(token, timestamp, nonce, encrypted, "bad") {
		t.Fatal("bad signature should not match")
	}
}

func TestParseWeComCallbackUsesProtocolPKCS7BlockSize(t *testing.T) {
	token := "callback-token"
	timestamp := "1720704896"
	nonce := "nonce"
	corpID := "ww1234567890abcd"
	key := []byte("0123456789abcdef0123456789abcdef")
	aesKey := base64.RawStdEncoding.EncodeToString(key)
	content := "搜影视"

	var plain []byte
	padding := 0
	for padding <= aes.BlockSize {
		message := []byte("<xml><FromUserName><![CDATA[user01]]></FromUserName><MsgType><![CDATA[text]]></MsgType><Content><![CDATA[" + content + "]]></Content></xml>")
		plain = append([]byte("0123456789abcdef"), make([]byte, 4)...)
		binary.BigEndian.PutUint32(plain[16:20], uint32(len(message)))
		plain = append(plain, message...)
		plain = append(plain, corpID...)
		padding = wecomPKCS7BlockSize - len(plain)%wecomPKCS7BlockSize
		if padding <= aes.BlockSize {
			content += "x"
		}
	}
	plain = append(plain, bytes.Repeat([]byte{byte(padding)}, padding)...)

	block, err := aes.NewCipher(key)
	if err != nil {
		t.Fatal(err)
	}
	cipherText := make([]byte, len(plain))
	cipher.NewCBCEncrypter(block, key[:block.BlockSize()]).CryptBlocks(cipherText, plain)
	encrypted := base64.StdEncoding.EncodeToString(cipherText)
	parts := []string{token, timestamp, nonce, encrypted}
	slices.Sort(parts)
	sum := sha1.Sum([]byte(strings.Join(parts, "")))
	signature := hex.EncodeToString(sum[:])
	body := []byte("<xml><Encrypt><![CDATA[" + encrypted + "]]></Encrypt></xml>")

	flowpan := &Flowpan{config: core.Config{
		InteractionWeComToken:          token,
		InteractionWeComEncodingAESKey: aesKey,
		InteractionWeComCorpID:         corpID,
	}}
	got, err := flowpan.ParseWeComCallback(signature, timestamp, nonce, body)
	if err != nil {
		t.Fatal(err)
	}
	if got.Channel != "wecom" || got.Sender != "user01" || got.Text != content {
		t.Fatalf("unexpected callback: %+v", got)
	}
}

func TestInteractionTaskStateFlow(t *testing.T) {
	paths := core.Paths{ConfigDir: t.TempDir()}
	task, err := createInteractionTask(paths, InteractionTask{
		Channel:    "telegram",
		Sender:     "123",
		RawText:    "https://115.com/s/demo?password=abcd",
		ParsedJSON: "{}",
		TargetPath: "/FlowpanTransfer",
		Status:     interactionStatusQueued,
		Stage:      "parse",
		Message:    "queued",
	})
	if err != nil {
		t.Fatal(err)
	}
	task, err = updateInteractionTask(paths, task.ID, interactionStatusSuccess, "done", "ok", 7, "tool", "", `{"ok":true}`, `{"generated":1}`)
	if err != nil {
		t.Fatal(err)
	}
	if task.Status != interactionStatusSuccess || task.Stage != "done" || task.LinkTransferTaskID != 7 {
		t.Fatalf("unexpected task after update: %+v", task)
	}
	tasks, err := listInteractionTasks(paths, 10)
	if err != nil {
		t.Fatal(err)
	}
	if len(tasks) != 1 || tasks[0].ID != task.ID {
		t.Fatalf("unexpected tasks: %+v", tasks)
	}
	if got := filepath.Base(filepath.Join(paths.ConfigDir, "interaction.db")); got != "interaction.db" {
		t.Fatalf("unexpected db name: %s", got)
	}
}

func TestInteractionTestNotifyValidatesChannelConfig(t *testing.T) {
	flowpan := &Flowpan{}
	if err := flowpan.TestInteractionNotify(context.Background(), InteractionTestRequest{Channel: "telegram"}); err == nil {
		t.Fatal("telegram test should fail when config is incomplete")
	}
	flowpan.config = core.Config{InteractionWeComEnabled: true, InteractionWeComNotifyTo: "user1"}
	if err := flowpan.TestInteractionNotify(context.Background(), InteractionTestRequest{Channel: "wecom"}); err == nil {
		t.Fatal("wecom test should fail when corp config is incomplete")
	}
	if err := flowpan.TestInteractionNotify(context.Background(), InteractionTestRequest{Channel: "unknown"}); err == nil {
		t.Fatal("unknown channel should fail")
	}
}

func TestInteractionDirectMessageFallsBackToChatID(t *testing.T) {
	flowpan := &Flowpan{}
	if err := flowpan.sendInteractionDirectMessage(context.Background(), InteractionInboundMessage{
		Channel: "telegram",
		ChatID:  "123456",
	}, "hello"); err != nil {
		t.Fatalf("telegram direct message should noop without token: %v", err)
	}
}

func TestIsInteractionStatusCommand(t *testing.T) {
	for _, input := range []string{"状态", "仪表盘", "/status", "/status@flowpan_bot", "flowpan 状态", "fp dashboard"} {
		if !IsInteractionStatusCommand(input) {
			t.Fatalf("%q should parse as status command", input)
		}
	}
	for _, input := range []string{"搜 盗墓笔记", "赌狗签到", "https://115.com/s/demo"} {
		if IsInteractionStatusCommand(input) {
			t.Fatalf("%q should not parse as status command", input)
		}
	}
}

func TestIsInteractionEventIncrementalCommand(t *testing.T) {
	for _, input := range []string{"事件增量", "增量", "STRM 事件增量", "/eventsync", "/eventsync@flowpan_bot", "/incremental", "flowpan 事件增量", "fp eventsync"} {
		if !IsInteractionEventIncrementalCommand(input) {
			t.Fatalf("%q should parse as event incremental command", input)
		}
	}
	for _, input := range []string{"状态", "搜 盗墓笔记", "赌狗签到", "https://115.com/s/demo"} {
		if IsInteractionEventIncrementalCommand(input) {
			t.Fatalf("%q should not parse as event incremental command", input)
		}
	}
}

func TestIsInteractionFullSyncCommand(t *testing.T) {
	for _, input := range []string{"全量", "全量同步", "STRM 全量同步", "/fullsync", "/fullsync@flowpan_bot", "flowpan 全量同步", "fp full"} {
		if !IsInteractionFullSyncCommand(input) {
			t.Fatalf("%q should parse as full sync command", input)
		}
	}
	for _, input := range []string{"状态", "增量同步", "搜 盗墓笔记", "https://115.com/s/demo"} {
		if IsInteractionFullSyncCommand(input) {
			t.Fatalf("%q should not parse as full sync command", input)
		}
	}
}

func TestInteractionTextLooksLikeLinkTask(t *testing.T) {
	if !InteractionTextLooksLikeLinkTask("ed2k://|file|demo.mkv|123|48b436f0fa8393e6613af9069eb01f23|/") {
		t.Fatal("expected ed2k to stay on link-transfer path")
	}
	if InteractionTextLooksLikeLinkTask("系统正常吗") {
		t.Fatal("plain text should not look like a link task")
	}
}

func TestProcessInteractionStatusMessageCreatesTask(t *testing.T) {
	flowpan := &Flowpan{
		paths: core.Paths{ConfigDir: t.TempDir()},
		config: core.Config{
			InteractionTelegramAllowed: "12345",
		},
	}
	task, err := flowpan.ProcessInteractionStatusMessage(context.Background(), InteractionInboundMessage{
		Channel: "telegram",
		Sender:  "12345",
		ChatID:  "12345",
		Text:    "状态",
	}, "Flowpan 状态\nCPU：1.0%")
	if err != nil {
		t.Fatal(err)
	}
	if task.Status != interactionStatusSuccess || task.Stage != "done" {
		t.Fatalf("unexpected task = %+v", task)
	}
	tasks, err := listInteractionTasks(flowpan.paths, 10)
	if err != nil {
		t.Fatal(err)
	}
	if len(tasks) != 1 || tasks[0].Stage != "done" || !strings.Contains(tasks[0].Message, "仪表盘状态") {
		t.Fatalf("unexpected tasks = %+v", tasks)
	}
}

func TestProcessInteractionEventIncrementalMessageCreatesTask(t *testing.T) {
	flowpan := &Flowpan{
		paths: core.Paths{ConfigDir: t.TempDir()},
		config: core.Config{
			InteractionTelegramAllowed: "12345",
		},
	}
	task, err := flowpan.ProcessInteractionEventIncrementalMessage(context.Background(), InteractionInboundMessage{
		Channel: "telegram",
		Sender:  "12345",
		ChatID:  "12345",
		Text:    "事件增量",
	}, "http://127.0.0.1:8080", func(ctx context.Context, baseURL string) (IncrementalSyncResult, error) {
		if baseURL == "" {
			t.Fatal("baseURL should be passed to runner")
		}
		return IncrementalSyncResult{Events: 2, Directories: 1, Generated: 1, Reused: 1}, nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if task.Status != interactionStatusSuccess || task.Stage != "done" || !strings.Contains(task.Message, "事件增量完成") {
		t.Fatalf("unexpected task = %+v", task)
	}
}

func TestProcessInteractionFullSyncMessageCreatesTask(t *testing.T) {
	flowpan := &Flowpan{
		paths:  core.Paths{ConfigDir: t.TempDir()},
		config: core.Config{InteractionTelegramAllowed: "12345"},
	}
	task, err := flowpan.ProcessInteractionFullSyncMessage(context.Background(), InteractionInboundMessage{
		Channel: "telegram", Sender: "12345", ChatID: "12345", Text: "全量同步",
	}, "http://127.0.0.1:8080", func(ctx context.Context, baseURL string) (StrmGenerateResult, error) {
		if baseURL == "" {
			t.Fatal("baseURL should be passed to runner")
		}
		return StrmGenerateResult{Total: 2, Generated: 1, Reused: 1}, nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if task.Status != interactionStatusSuccess || task.Stage != "done" || !strings.Contains(task.Message, "全量同步完成") {
		t.Fatalf("unexpected task = %+v", task)
	}
}

func TestTelegramMessageChunks(t *testing.T) {
	short := telegramMessageChunks("hello")
	if len(short) != 1 || short[0] != "hello" {
		t.Fatalf("short chunks = %#v", short)
	}
	longText := strings.Repeat("一", 3900) + "\n" + strings.Repeat("二", 100)
	chunks := telegramMessageChunks(longText)
	if len(chunks) != 2 {
		t.Fatalf("chunks = %d, want 2", len(chunks))
	}
	for i, chunk := range chunks {
		if len([]rune(chunk)) > 3800 {
			t.Fatalf("chunk %d length = %d, want <= 3800", i, len([]rune(chunk)))
		}
	}
}

func TestFormatInteractionLinkTaskDirectReply(t *testing.T) {
	reply := formatInteractionLinkTaskDirectReply(InteractionTask{
		ID:                 12,
		Status:             interactionStatusSuccess,
		Stage:              "done",
		TargetPath:         "/测试/待整理",
		LinkTransferTaskID: 34,
		Message:            "转存成功 1，失败 0，跳过 0；STRM 增量完成：生成 1，复用 0，删除 0，失败 0",
	})
	for _, want := range []string{"链接任务完成", "任务 ID：12", "阶段：done", "目标目录：/测试/待整理", "转存任务 ID：34", "STRM 增量完成"} {
		if !strings.Contains(reply, want) {
			t.Fatalf("reply = %q, missing %q", reply, want)
		}
	}
	if strings.TrimSpace(reply) == "" || strings.TrimSpace(reply) == "收到。" || strings.TrimSpace(reply) == "收到" {
		t.Fatalf("reply = %q, should be a useful summary", reply)
	}

	failed := formatInteractionLinkTaskDirectReply(InteractionTask{
		Status:      interactionStatusFailed,
		Stage:       "transfer",
		Message:     "转存失败：cookie expired",
		ErrorReason: "cookie expired",
	})
	if !strings.Contains(failed, "链接任务失败") || !strings.Contains(failed, "转存失败") {
		t.Fatalf("failed reply = %q, want failure summary", failed)
	}
}

func TestProcessInteractionMessageSkipsNonLink(t *testing.T) {
	flowpan := &Flowpan{
		paths: core.Paths{ConfigDir: t.TempDir()},
		config: core.Config{
			InteractionTelegramAllowed: "12345",
		},
	}
	task, err := flowpan.ProcessInteractionMessage(context.Background(), InteractionInboundMessage{
		Channel: "telegram",
		Sender:  "12345",
		ChatID:  "12345",
		Text:    "查日志、定位异常",
	}, "")
	if err == nil {
		t.Fatal("ProcessInteractionMessage() error = nil, want non-link rejected")
	}
	if task.Stage != "parse" {
		t.Fatalf("task.Stage = %q, want parse", task.Stage)
	}
	if task.Status != interactionStatusSkipped {
		t.Fatalf("task.Status = %q, want skipped", task.Status)
	}
	if !strings.Contains(task.Message, "未识别到可处理") {
		t.Fatalf("task.Message = %q, want parse message", task.Message)
	}
	tasks, err := listInteractionTasks(flowpan.paths, 10)
	if err != nil {
		t.Fatal(err)
	}
	if len(tasks) != 1 || tasks[0].Stage != "parse" {
		t.Fatalf("unexpected tasks = %+v", tasks)
	}
}
