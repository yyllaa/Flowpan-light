package pluginwasm

import (
	"fmt"

	"flowpan/app/pluginapi"
)

func MediaScrapeContext(v Invocation) (pluginapi.MediaScrapeCall, error) {
	if v.Mode != pluginapi.MediaScrapeMode || v.Request.MediaScrape == nil {
		return pluginapi.MediaScrapeCall{}, fmt.Errorf("缺少宿主刮削上下文")
	}
	call := *v.Request.MediaScrape
	return call, call.Validate()
}

func MediaScrapeReply(result pluginapi.MediaScrapeResult) (pluginapi.Result, error) {
	if err := result.Validate(); err != nil {
		return pluginapi.Result{}, err
	}
	return pluginapi.Result{Data: map[string]any{pluginapi.MediaScrapeMode: result}}, nil
}
