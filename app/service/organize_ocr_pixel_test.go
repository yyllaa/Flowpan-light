package service

import "testing"

func TestOrganizeFilenameOCRResolution(t *testing.T) {
	v := newOrganizeVideoInfo("Once.Upon.A.Time.In.The.Middle.East.2026.Pm.WEB-DL.1O8Op.mkv", 0, OrganizeConfigPayload{})
	if v.EnName != "Once Upon A Time In The Middle East" {
		t.Fatalf("english title=%q", v.EnName)
	}
	if v.Year != "2026" || v.Type != "movie" {
		t.Fatalf("identity year=%q type=%q", v.Year, v.Type)
	}
	if v.ResourceSource != "WEB-DL" {
		t.Fatalf("source=%q", v.ResourceSource)
	}
	if v.ResourcePix != "1080p" {
		t.Fatalf("resource pixel=%q, want 1080p", v.ResourcePix)
	}
}

func TestOrganizeFilenameStandardResolutionUnchanged(t *testing.T) {
	v := newOrganizeVideoInfo("The.Dark.Knight.2008.1080p.mkv", 0, OrganizeConfigPayload{})
	if v.EnName != "The Dark Knight" || v.ResourcePix != "1080p" {
		t.Fatalf("title=%q resource pixel=%q", v.EnName, v.ResourcePix)
	}
}
