package pluginwasm

import (
	"fmt"

	"flowpan/app/pluginapi"
)

func PTAdapterContext(v Invocation) (pluginapi.PTAdapterCall, error) {
	if v.Mode != pluginapi.PTAdapterMode || v.Request.PTAdapter == nil {
		return pluginapi.PTAdapterCall{}, fmt.Errorf("缺少宿主 PT 站点适配器上下文")
	}
	call := *v.Request.PTAdapter
	return call, call.Validate()
}

func PTAdapterReply(operation string, result pluginapi.PTAdapterResult) (pluginapi.Result, error) {
	if err := result.Validate(operation); err != nil {
		return pluginapi.Result{}, err
	}
	return pluginapi.Result{Data: map[string]any{pluginapi.PTAdapterMode: result}}, nil
}

func PTAdapterHTTP(request pluginapi.PTAdapterHTTPRequest) (pluginapi.PTAdapterHTTPResponse, error) {
	var response pluginapi.PTAdapterHTTPResponse
	if err := request.Validate(); err != nil {
		return response, err
	}
	err := Call("pt.http", request, &response)
	return response, err
}
