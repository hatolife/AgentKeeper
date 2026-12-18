package main

import (
	"io/fs"
	"testing"
)

func TestWBSCandidates(t *testing.T) {
	const ready = "- [WBS-144](../v0.0.2/issue/WBS-144.md)（Windows・Unity）"
	files := map[string]string{
		"plan/README.md": "## 前の節\n" + ready + "\n## 並行可能な作業\n" + ready +
			"\n- [WBS-145](../v0.1.0/issue/WBS-145.md)\n## 後の節\n" + ready,
		"v0.0.2/issue/WBS-144.md": "- 状態：検証待ち。未着手・割り当てなし。着手可能。",
		"v0.1.0/issue/WBS-145.md": "- 状態：作業中。\n- 担当：担当者。",
	}
	read := func(path string) (string, error) {
		if body, ok := files[path]; ok {
			return body, nil
		}
		return "", fs.ErrNotExist
	}
	got, err := wbsCandidates("revision", read)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 || got[0].ID != "WBS-144" || got[0].Assignment != "未着手・割り当てなし" ||
		got[1].Ticket != "v0.1.0/issue/WBS-145.md" || got[1].Assignment != "確認待ち" {
		t.Fatalf("unexpected candidates: %+v", got)
	}
	files["plan/README.md"] = "## 並行可能な作業\n" + ready + "\n" + ready
	if _, err := wbsCandidates("revision", read); err == nil {
		t.Fatal("duplicate link accepted")
	}
	delete(files, "v0.0.2/issue/WBS-144.md")
	files["plan/README.md"] = "## 並行可能な作業\n" + ready
	if _, err := wbsCandidates("revision", read); err == nil {
		t.Fatal("missing ticket accepted")
	}
}
