package kmedia

import "testing"

func TestMediaFile(t *testing.T) {
	u := &Unit{Files: []File{
		{ID: "VidHD001", Type: "video", Language: "he", Size: 400},
		{ID: "VidHLS01", Type: "video", Language: "he", Size: 10, IsHLS: true},
		{ID: "VidNHD01", Type: "video", Language: "he", Size: 200},
		{ID: "AudRu001", Type: "audio", Language: "ru", MimeType: "audio/mpeg"},
	}}
	if f := MediaFile(u, "he"); f == nil || f.ID != "VidNHD01" {
		t.Fatalf("%+v", f)
	}
	if f := MediaFile(u, "ru"); f == nil || f.ID != "AudRu001" {
		t.Fatalf("%+v", f)
	}
	if f := MediaFile(u, "en"); f != nil {
		t.Fatalf("%+v", f)
	}
	u.Files = append(u.Files, File{ID: "AudHe001", Type: "audio", Language: "he", MimeType: "audio/mpeg"})
	if f := MediaFile(u, "he"); f == nil || f.ID != "AudHe001" {
		t.Fatalf("%+v", f)
	}
}
