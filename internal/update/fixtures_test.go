package update

import (
	"archive/tar"
	"archive/zip"
	"bytes"
	"compress/gzip"
	"crypto/sha256"
	"encoding/hex"
	"io/fs"
	"testing"
)

func digestOf(data []byte) string {
	sum := sha256.Sum256(data)
	return "sha256:" + hex.EncodeToString(sum[:])
}

func releaseWithAsset(engine Engine, tag, assetName, assetURL string, data []byte) Release {
	version, err := normalizeVersion(engine, tag)
	if err != nil {
		panic(err)
	}
	return Release{
		Engine:  engine,
		Tag:     tag,
		Version: version,
		Assets: []Asset{{
			Name:   assetName,
			Size:   int64(len(data)),
			Digest: digestOf(data),
			URL:    assetURL,
		}},
	}
}

type zipMember struct {
	name string
	body []byte
	mode fs.FileMode
}

func zipFixture(t *testing.T, members ...zipMember) []byte {
	t.Helper()
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	for _, member := range members {
		hdr := &zip.FileHeader{Name: member.name, Method: zip.Deflate}
		if member.mode != 0 {
			hdr.SetMode(member.mode)
		}
		w, err := zw.CreateHeader(hdr)
		if err != nil {
			t.Fatalf("create zip member %q: %v", member.name, err)
		}
		if _, err := w.Write(member.body); err != nil {
			t.Fatalf("write zip member %q: %v", member.name, err)
		}
	}
	if err := zw.Close(); err != nil {
		t.Fatalf("close zip: %v", err)
	}
	return buf.Bytes()
}

type tarMember struct {
	name     string
	body     []byte
	mode     int64
	typeflag byte
	linkname string
}

func tarFixture(t *testing.T, members ...tarMember) []byte {
	t.Helper()
	var buf bytes.Buffer
	gz := gzip.NewWriter(&buf)
	tw := tar.NewWriter(gz)
	for _, member := range members {
		mode := member.mode
		if mode == 0 {
			mode = 0o644
		}
		typeflag := member.typeflag
		if typeflag == 0 {
			typeflag = tar.TypeReg
		}
		hdr := &tar.Header{
			Name:     member.name,
			Mode:     mode,
			Size:     int64(len(member.body)),
			Typeflag: typeflag,
			Linkname: member.linkname,
		}
		if typeflag != tar.TypeReg {
			hdr.Size = 0
		}
		if err := tw.WriteHeader(hdr); err != nil {
			t.Fatalf("write tar header %q: %v", member.name, err)
		}
		if typeflag == tar.TypeReg {
			if _, err := tw.Write(member.body); err != nil {
				t.Fatalf("write tar member %q: %v", member.name, err)
			}
		}
	}
	if err := tw.Close(); err != nil {
		t.Fatalf("close tar: %v", err)
	}
	if err := gz.Close(); err != nil {
		t.Fatalf("close gzip: %v", err)
	}
	return buf.Bytes()
}
