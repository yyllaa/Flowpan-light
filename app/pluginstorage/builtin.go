package pluginstorage

import (
	"context"
	"encoding/hex"
	"net/http"
	"strings"
	"time"

	"flowpan/app/core"
	"flowpan/app/guangyaprovider"
	"flowpan/app/pluginapi"
	"flowpan/app/pluginruntime"
)

type storageTransport func(*http.Request) (*http.Response, error)

func (f storageTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	return f(req)
}

// Existing directory checkpoints and queued writes include the adapter
// revision. Carry over their legacy fingerprint for the same remote identity.
func (d *driver) restoreSourceRevisions(ctx context.Context, paths core.Paths) error {
	sources, err := core.LoadStorageSourcesByProvider(ctx, paths, d.definition.ID)
	if err != nil {
		return err
	}
	d.legacyRevisions = make(map[string]string, len(sources))
	for id, source := range sources {
		_, legacy, _ := strings.Cut(source.Revision, ":")
		if len(legacy) == 64 {
			if _, err := hex.DecodeString(legacy); err == nil {
				d.legacyRevisions[id] = legacy
			}
		}
	}
	return nil
}

func (d *driver) executeBuiltin(ctx context.Context, call *pluginapi.StorageCall) (pluginapi.Result, error) {
	client, err := d.networkClient()
	if err != nil {
		return pluginapi.Result{}, err
	}
	transport := client.Transport
	if transport == nil {
		transport = http.DefaultTransport
	}
	client.Transport = storageTransport(func(req *http.Request) (*http.Response, error) {
		if err := core.WaitAPIRequestStart(req.Context()); err != nil {
			return nil, err
		}
		pluginruntime.RecordStorageAPIRequest(req.Context(), d.definition.ID, d.definition.Name, call.Account, req)
		return transport.RoundTrip(req)
	})
	ctx, cancel := context.WithTimeout(ctx, 60*time.Second)
	defer cancel()
	return guangyaprovider.Execute(ctx, call, client)
}
