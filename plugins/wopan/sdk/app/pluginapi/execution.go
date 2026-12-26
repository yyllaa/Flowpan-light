package pluginapi

import (
	"context"
	"encoding/json"
)

type Scope struct {
	CapabilityBindings   map[string]string   `json:"capability_bindings,omitempty"`
	EmbyInstances        []string            `json:"emby_instances,omitempty"`
	AutomaticDirectories bool                `json:"automatic_directories,omitempty"`
	DisabledTools        []string            `json:"disabled_tools,omitempty"`
	Accounts             []string            `json:"accounts,omitempty"`
	Directories          []string            `json:"directories,omitempty"`
	AccountDirectories   map[string][]string `json:"account_directories"`
	AccountDirectoryIDs  map[string][]string `json:"account_directory_ids,omitempty"`
}
type Request struct {
	Capability  *CapabilityInvocation `json:"capability,omitempty"`
	Recognition *RecognitionCall      `json:"recognition,omitempty"`
	MediaScrape *MediaScrapeCall      `json:"media_scrape,omitempty"`
	PTAdapter   *PTAdapterCall        `json:"pt_adapter,omitempty"`
	Interaction *InteractionInput     `json:"interaction,omitempty"`
	Storage     *StorageCall          `json:"storage,omitempty"`
	TaskID      string                `json:"task_id"`
	PluginID    string                `json:"plugin_id"`
	Version     string                `json:"version"`
	ActionID    string                `json:"action_id"`
	Input       map[string]any        `json:"input,omitempty"`
	Config      map[string]any        `json:"config,omitempty"`
	Scope       Scope                 `json:"scope"`
	Confirmed   bool                  `json:"confirmed"`
	Schedule    *ScheduleTrigger      `json:"schedule,omitempty"`
	Event       *Event                `json:"event,omitempty"`
}
type Event struct {
	ID            string          `json:"id"`
	Type          string          `json:"type"`
	SchemaVersion int             `json:"schema_version"`
	Scope         Scope           `json:"scope"`
	OccurredAt    string          `json:"occurred_at"`
	Cause         string          `json:"cause,omitempty"`
	Data          json.RawMessage `json:"data"`
}
type Subscription struct {
	Type   string `json:"type"`
	Action string `json:"action"`
}
type Contribution struct {
	Point       string   `json:"point"`
	Label       string   `json:"label"`
	Action      string   `json:"action"`
	FileTypes   []string `json:"file_types,omitempty"`
	SourceTypes []string `json:"source_types,omitempty"`
}

func ValidEventType(t string) bool {
	switch t {
	case "file.changed", "organize.completed", "audiobook.changed", "task.completed", "emby.library.changed", "emby.playback.changed":
		return true
	}
	return false
}

type Progress struct {
	Done       int64           `json:"done"`
	Total      int64           `json:"total"`
	Percent    float64         `json:"percent"`
	Message    string          `json:"message,omitempty"`
	Checkpoint json.RawMessage `json:"checkpoint,omitempty"`
}
type requestKey struct{}
type progressKey struct{}

func WithRequest(ctx context.Context, r Request) context.Context {
	return context.WithValue(ctx, requestKey{}, r)
}
func CurrentRequest(ctx context.Context) (Request, bool) {
	r, ok := ctx.Value(requestKey{}).(Request)
	return r, ok
}
func WithProgress(ctx context.Context, f func(Progress) error) context.Context {
	return context.WithValue(ctx, progressKey{}, f)
}
func ReportProgress(ctx context.Context, p Progress) error {
	if f, ok := ctx.Value(progressKey{}).(func(Progress) error); ok {
		return f(p)
	}
	return nil
}
