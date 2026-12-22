package migrate

import (
	"testing"
	"testing/fstest"
)

func TestLoad(t *testing.T) {
	fsys := fstest.MapFS{
		"0010_late.up.sql":     {Data: []byte("select 10")},
		"0002_second.up.sql":   {Data: []byte("select 2")},
		"0002_second.down.sql": {Data: []byte("ignored")},
	}
	got, err := Load(fsys)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 || got[0].Version != 2 || got[0].Name != "second" || got[1].Version != 10 || got[1].SQL != "select 10" {
		t.Errorf("got %+v, want versions 2 then 10", got)
	}
}

func TestLoadRejects(t *testing.T) {
	for name, fsys := range map[string]fstest.MapFS{
		"no name":   {"0001.up.sql": {}},
		"bad num":   {"x_name.up.sql": {}},
		"duplicate": {"0001_a.up.sql": {}, "1_b.up.sql": {}},
	} {
		if _, err := Load(fsys); err == nil {
			t.Errorf("%s: want error", name)
		}
	}
}
