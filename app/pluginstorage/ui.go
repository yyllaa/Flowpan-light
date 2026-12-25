package pluginstorage

import (
	"context"
	"encoding/json"
	"fmt"
	"time"

	"flowpan/app/accounts"
	"flowpan/app/pluginapi"
)

func (d *driver) formFields(scope string) ([]pluginapi.Field, error) {
	if scope == "account" {
		return d.definition.Fields, nil
	}
	switch scope {
	case "upload", "organize", "audiobook", "music", "fuse":
		return d.definition.TaskFields[scope], nil
	}
	return nil, fmt.Errorf("网盘设置类型无效")
}

func normalizeFields(fields []pluginapi.Field, stored, incoming map[string]any, required bool) (map[string]any, error) {
	values := pluginapi.StorageDefaults(fields, stored)
	byKey := map[string]pluginapi.Field{}
	for _, f := range fields {
		byKey[f.Key] = f
	}
	for key, v := range incoming {
		f, ok := byKey[key]
		if !ok {
			return nil, fmt.Errorf("未知账号字段：%s", key)
		}
		if f.ReadOnly {
			if !pluginapi.StorageEqual(v, values[key]) {
				return nil, fmt.Errorf("%s 为只读字段", f.Label)
			}
			continue
		}
		if f.Type == "secret" && v == "" {
			continue
		}
		if v == nil {
			delete(values, key)
			continue
		}
		if err := pluginapi.ValidateStorageValue(f, v); err != nil {
			return nil, err
		}
		values[key] = v
	}
	for _, f := range fields {
		if !pluginapi.StorageFieldVisible(fields, f, values) {
			continue
		}
		if required && f.Required && (values[f.Key] == nil || values[f.Key] == "") {
			return nil, fmt.Errorf("请填写%s", f.Label)
		}
		if v, ok := values[f.Key]; ok {
			if err := pluginapi.ValidateStorageValue(f, v); err != nil {
				return nil, err
			}
		}
	}
	return values, nil
}

func (d *driver) fieldOptions(ctx context.Context, a account, scope string, f pluginapi.Field, values map[string]any) ([]pluginapi.Option, error) {
	if f.OptionsSource == "" {
		return f.Options, nil
	}
	ctx, cancel := context.WithTimeout(ctx, 8*time.Second)
	defer cancel()
	var options []pluginapi.Option
	// Options calls carry a draft only to their owning WASM module.
	if scope == "account" {
		a.Settings = values
	}
	ctx = withFormDraft(ctx, scope, values)
	if err := d.invoke(ctx, a, "ui.options", pluginapi.StorageParams{Field: f.Key}, nil, &options); err != nil {
		return nil, err
	}
	if err := pluginapi.ValidateStorageOptions(options); err != nil {
		return nil, err
	}
	return options, nil
}

type formDraftKey struct{}
type formDraft struct {
	scope  string
	values map[string]any
}

func withFormDraft(ctx context.Context, scope string, values map[string]any) context.Context {
	return context.WithValue(ctx, formDraftKey{}, formDraft{scope, values})
}

func (d *driver) validateChoices(ctx context.Context, a account, scope string, fields []pluginapi.Field, values map[string]any) error {
	for _, f := range fields {
		if f.OptionsSource == "" || !pluginapi.StorageFieldVisible(fields, f, values) || values[f.Key] == nil || values[f.Key] == "" {
			continue
		}
		opts, err := d.fieldOptions(ctx, a, scope, f, values)
		if err != nil {
			return err
		}
		ok := false
		for _, o := range opts {
			if o.Value == values[f.Key] {
				ok = true
				break
			}
		}
		if !ok {
			return fmt.Errorf("%s 选项已变化，请重新选择", f.Label)
		}
	}
	return nil
}

func (d *driver) Form(ctx context.Context, ref accounts.Ref, req accounts.FormRequest) (accounts.FormView, error) {
	a, err := d.load(ctx, ref.ID)
	if err != nil {
		return accounts.FormView{}, err
	}
	if err = d.unchanged(ctx, a); err != nil {
		return accounts.FormView{}, err
	}
	fields, err := d.formFields(req.Scope)
	if err != nil {
		return accounts.FormView{}, err
	}
	var stored map[string]any
	if req.Scope == "account" {
		stored = a.Settings
	}
	values, err := normalizeFields(fields, stored, req.Values, req.Validate)
	if err != nil {
		return accounts.FormView{}, err
	}
	view := accounts.FormView{Values: map[string]any{}, Revision: a.Revision}
	view.Fields, _ = json.Marshal(fields)
	if string(view.Fields) == "null" {
		view.Fields = json.RawMessage(`[]`)
	}
	if req.Field != "" {
		found := false
		for _, f := range fields {
			if f.Key != req.Field {
				continue
			}
			found = true
			if f.Type != "select" || !pluginapi.StorageFieldVisible(fields, f, values) {
				return view, fmt.Errorf("网盘选项字段不可用")
			}
			opts, e := d.fieldOptions(ctx, a, req.Scope, f, values)
			if e != nil {
				return view, e
			}
			view.Options = []accounts.FormOption{}
			for _, o := range opts {
				view.Options = append(view.Options, accounts.FormOption{Value: o.Value, Label: o.Label})
			}
		}
		if !found {
			return view, fmt.Errorf("网盘选项字段不存在")
		}
	}
	if req.Validate {
		if err = d.validateChoices(ctx, a, req.Scope, fields, values); err != nil {
			return view, err
		}
	}
	for _, f := range fields {
		if f.Type != "secret" {
			if v, ok := values[f.Key]; ok {
				view.Values[f.Key] = v
			}
		}
	}
	if req.Validate {
		view.Values = pluginapi.ActiveStorageValues(fields, view.Values)
	}
	return view, nil
}
