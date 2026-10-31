package pluginhost_test

import (
	"context"
	"fmt"

	"flowpan/app/pluginapi"
	"flowpan/app/pluginhost"
)

// A new tool supplies a definition and handlers. The same host/API/card renders
// and dispatches it without adding state or methods to the root Vue app.
func ExampleNew() {
	host, err := pluginhost.New(pluginhost.Adapter{
		Definition: pluginapi.Definition{SchemaVersion: 2, APIVersion: "1", ID: "sample.count", Name: "数量检查", Version: "1.0.0", Runtime: "builtin", ConfigVersion: 1,
			Actions:      []pluginapi.Action{{ID: "inspect", Label: "检测", Kind: "probe", Icon: "search"}},
			ResultFields: []pluginapi.ResultField{{Key: "count", Label: "数量"}}},
		Read: func(context.Context) (pluginapi.Snapshot, error) {
			return pluginapi.Snapshot{Config: map[string]any{}, State: pluginapi.State{Enabled: true, Configured: true, Label: "可用"}}, nil
		},
		Execute: func(context.Context, string) (pluginapi.Result, error) {
			return pluginapi.Result{Message: "检测完成", Data: map[string]any{"count": 3}}, nil
		},
	})
	if err != nil {
		panic(err)
	}
	result, err := host.Execute(context.Background(), "sample.count", "inspect", false)
	if err != nil {
		panic(err)
	}
	fmt.Println(host.IDs()[0], result.Message, result.Data["count"])
	// Output: sample.count 检测完成 3
}
