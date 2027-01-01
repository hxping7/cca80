package music

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"firerouter-panel/internal/store"
)

func newTestMusic(t *testing.T) *Service {
	st, err := store.New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	return New(st, st.Dir(), nil, nil)
}

func TestScanLocalLibrary(t *testing.T) {
	s := newTestMusic(t)
	musicDir := filepath.Join(s.dataDir, "music")
	_ = os.MkdirAll(musicDir, 0o700)
	if err := os.WriteFile(filepath.Join(musicDir, "mysong.mp3"), []byte("fake"), 0o600); err != nil {
		t.Fatal(err)
	}
	lib := s.Library("", "all", true)
	if lib.Counts.Total != 1 || lib.Counts.Local != 1 {
		t.Fatalf("counts = %+v", lib.Counts)
	}
	tr := lib.Tracks[0]
	if tr.Title != "mysong" || tr.Source != "local" || tr.Ext != ".mp3" {
		t.Fatalf("track = %+v", tr)
	}
	if tr.Rel == "" || tr.Rel == filepath.Join(musicDir, "mysong.mp3") {
		t.Fatalf("rel leaks absolute path: %q", tr.Rel)
	}
	if tr.ID == "" || len(tr.ID) != 16 {
		t.Fatalf("id = %q", tr.ID)
	}
	if s.TrackByID(tr.ID) == nil {
		t.Fatal("track not found by id")
	}
}

func TestPlaylistValidation(t *testing.T) {
	s := newTestMusic(t)
	if _, err := s.CreatePlaylist("", nil); err == nil {
		t.Fatal("empty name rejected")
	}
	if _, err := s.CreatePlaylist(strings.Repeat("x", 81), nil); err == nil {
		t.Fatal("long name rejected")
	}
	p, err := s.CreatePlaylist("likes", []string{"a", "a", "b"})
	if err != nil {
		t.Fatal(err)
	}
	if len(p.TrackIDs) != 2 {
		t.Fatalf("dedup failed: %v", p.TrackIDs)
	}
}

func TestRadioValidation(t *testing.T) {
	s := newTestMusic(t)
	if _, err := s.CreateRadio("r", "ftp://example.com", ""); err == nil {
		t.Fatal("bad url rejected")
	}
	r, err := s.CreateRadio("radio", "https://example.com/stream", "desc")
	if err != nil {
		t.Fatal(err)
	}
	if s.RadioByID(r.ID) == nil {
		t.Fatal("radio missing")
	}
}

func uploadCode(err error) string {
	var ue *UploadError
	if errors.As(err, &ue) {
		return ue.Code
	}
	return ""
}

func TestSanitizeUploadName(t *testing.T) {
	valid := []struct{ in, want string }{
		{"song.mp3", "song.mp3"},
		{"My Song.FLAC", "My Song.flac"},
		{"C:\\fakepath\\周杰伦 - 晴天.MP3", "周杰伦 - 晴天.mp3"},
		{"../../evil/../track.wav", "track.wav"},
		{"a/b\\c.ogg", "c.ogg"},
		{"...hidden.m4a", "hidden.m4a"},
		{"  spaced.aac  ", "spaced.aac"},
	}
	for _, tc := range valid {
		got, err := SanitizeUploadName(tc.in)
		if err != nil || got != tc.want {
			t.Errorf("SanitizeUploadName(%q) = %q, %v; want %q", tc.in, got, err, tc.want)
		}
	}
	invalid := []struct{ in, code string }{
		{"", "invalid_filename"},
		{"..", "invalid_filename"},
		{"../..", "invalid_filename"},
		{".mp3", "invalid_filename"},
		{"bad\x00name.mp3", "invalid_filename"},
		{"bad\nname.mp3", "invalid_filename"},
		{"notes.txt", "unsupported_type"},
		{"noext", "unsupported_type"},
		{"archive.exe", "unsupported_type"},
	}
	for _, tc := range invalid {
		if _, err := SanitizeUploadName(tc.in); uploadCode(err) != tc.code {
			t.Errorf("SanitizeUploadName(%q) err=%v code=%q, want %q", tc.in, err, uploadCode(err), tc.code)
		}
	}
	long, err := SanitizeUploadName(strings.Repeat("长", 200) + ".MP3")
	if err != nil || len(long) > 180 || !strings.HasSuffix(long, ".mp3") || !strings.HasPrefix(long, "长") {
		t.Fatalf("long name sanitize: len=%d err=%v tail=%q", len(long), err, long[max(0, len(long)-8):])
	}
}

func TestSaveUploadAndRefresh(t *testing.T) {
	s := newTestMusic(t)
	musicDir := filepath.Join(s.dataDir, "music")

	first, err := s.SaveUpload("C:\\fakepath\\测试 歌曲.MP3", bytes.NewReader([]byte("fake-mp3-audio")), 1<<20)
	if err != nil {
		t.Fatal(err)
	}
	if first.Name != "测试 歌曲.mp3" || first.Size != 14 {
		t.Fatalf("first = %+v", first)
	}
	if first.Track.Source != "local" || first.Track.Ext != ".mp3" || first.Track.Title != "测试 歌曲" || len(first.Track.ID) != 16 {
		t.Fatalf("track = %+v", first.Track)
	}

	// 同名上传不覆盖，自动追加后缀。
	second, err := s.SaveUpload("测试 歌曲.mp3", bytes.NewReader([]byte("fake-mp3-audio-2")), 1<<20)
	if err != nil {
		t.Fatal(err)
	}
	if second.Name != "测试 歌曲 (1).mp3" {
		t.Fatalf("second name = %q", second.Name)
	}
	data, _ := os.ReadFile(filepath.Join(musicDir, "测试 歌曲.mp3"))
	if string(data) != "fake-mp3-audio" {
		t.Fatalf("original file overwritten: %q", data)
	}

	// 路径穿越文件名被清洗，文件仍落在 music 目录内。
	trav, err := s.SaveUpload("../../escape.wav", bytes.NewReader([]byte("RIFFfakewav")), 1<<20)
	if err != nil {
		t.Fatal(err)
	}
	if trav.Name != "escape.wav" || trav.Track.Rel != "escape.wav" {
		t.Fatalf("traversal upload = %+v", trav)
	}
	if _, err := os.Stat(filepath.Join(s.dataDir, "escape.wav")); !os.IsNotExist(err) {
		t.Fatalf("file escaped music dir: err=%v", err)
	}

	s.Refresh()
	lib := s.Library("", "all", false)
	if lib.Counts.Total != 3 || lib.Counts.Local != 3 {
		t.Fatalf("counts = %+v", lib.Counts)
	}
	if s.TrackByID(first.Track.ID) == nil || s.TrackByID(second.Track.ID) == nil || s.TrackByID(trav.Track.ID) == nil {
		t.Fatal("uploaded tracks missing after Refresh")
	}
	if p := s.AbsPath(first.Track.ID); p != filepath.Join(musicDir, "测试 歌曲.mp3") {
		t.Fatalf("abs path = %q", p)
	}
	entries, _ := os.ReadDir(musicDir)
	for _, e := range entries {
		if strings.HasSuffix(e.Name(), ".tmp") {
			t.Fatalf("temp upload file leaked: %s", e.Name())
		}
	}
}

func TestSaveUploadErrors(t *testing.T) {
	s := newTestMusic(t)
	musicDir := filepath.Join(s.dataDir, "music")

	cases := []struct {
		name     string
		fileName string
		data     []byte
		maxBytes int64
		code     string
	}{
		{"unsupported", "notes.txt", []byte("x"), 1024, "unsupported_type"},
		{"traversal-only", "..", []byte("x"), 1024, "invalid_filename"},
		{"empty", "empty.mp3", nil, 1024, "empty_file"},
		{"too-large", "big.wav", bytes.Repeat([]byte{1}, 2048), 1024, "file_too_large"},
	}
	for _, tc := range cases {
		_, err := s.SaveUpload(tc.fileName, bytes.NewReader(tc.data), tc.maxBytes)
		if uploadCode(err) != tc.code {
			t.Errorf("%s: err=%v code=%q want %q", tc.name, err, uploadCode(err), tc.code)
		}
	}
	if entries, _ := os.ReadDir(musicDir); len(entries) != 0 {
		t.Fatalf("failed uploads left files: %v", entries)
	}
}
