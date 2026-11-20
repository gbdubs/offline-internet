package install

import (
	"archive/tar"
	"bytes"
	"os"
	"path/filepath"
	"sort"
	"testing"
)

func TestUnpackTar(t *testing.T) {
	var buf bytes.Buffer
	tw := tar.NewWriter(&buf)
	add := func(name, body string, kind byte) {
		tw.WriteHeader(&tar.Header{Name: name, Mode: 0o644, Size: int64(len(body)), Typeflag: kind})
		tw.Write([]byte(body))
	}
	add("voice/", "", tar.TypeDir)
	add("voice/model.onnx", "weights", tar.TypeReg)
	add("voice/espeak-ng-data/en_dict", "dict", tar.TypeReg)
	add("voice/test_wavs/0.wav", "wav", tar.TypeReg)
	add("voice/big.onnx", "unwanted", tar.TypeReg)
	add("voice/../../escape.txt", "no", tar.TypeReg)
	add("voice/._model.onnx", "mac metadata", tar.TypeReg)
	add("loose.txt", "no top folder", tar.TypeReg)
	tw.Close()

	root := t.TempDir()
	dir := filepath.Join(root, "content", "models", "voice-test")
	files, err := UnpackTar(&buf, dir, []string{"test_wavs/", "big.onnx"}, root)
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, f := range files {
		got = append(got, filepath.ToSlash(f.Path))
	}
	sort.Strings(got)
	want := []string{"content/models/voice-test/espeak-ng-data/en_dict", "content/models/voice-test/model.onnx"}
	if len(got) != len(want) || got[0] != want[0] || got[1] != want[1] {
		t.Fatalf("unpacked %v, want %v", got, want)
	}
	if b, _ := os.ReadFile(filepath.Join(dir, "model.onnx")); string(b) != "weights" {
		t.Errorf("model.onnx holds %q", b)
	}
	for _, p := range []string{filepath.Join(root, "escape.txt"), filepath.Join(root, "content", "escape.txt"), filepath.Join(dir, "big.onnx")} {
		if _, err := os.Stat(p); err == nil {
			t.Errorf("%s should not have been written", p)
		}
	}
}
