package locales

import (
	"encoding/json"
	"io/fs"
	"os"
	"reflect"
	"regexp"
	"slices"
	"strings"
	"testing"
)

func TestCatalogsCoverTheSameMessagesAndFormatArguments(t *testing.T) {
	var en, zh map[string]json.RawMessage
	for tag, target := range map[string]*map[string]json.RawMessage{"en": &en, "zh-Hans": &zh} {
		data, err := fs.ReadFile(files, tag+".json")
		if err != nil {
			t.Fatal(err)
		}
		if err := json.Unmarshal(data, target); err != nil {
			t.Fatal(err)
		}
	}
	if len(en) != len(zh) {
		t.Fatal("catalogs have different message counts")
	}
	verbs := regexp.MustCompile(`%%|%[+# 0-9.\-]*[vTtbcdoOxXUeEfFgGspqw]`)
	for key := range en {
		if key[0] == '@' {
			continue
		}
		if _, ok := zh[key]; !ok {
			t.Errorf("missing Chinese message: %s", key)
			continue
		}
		source, translated := Catalog.Format("en", key, nil), Catalog.Format("zh-Hans", key, nil)
		if source == "" || translated == "" {
			t.Errorf("empty message: %s", key)
		}
		if !reflect.DeepEqual(verbs.FindAllString(source, -1), verbs.FindAllString(translated, -1)) {
			t.Errorf("format arguments differ: %q / %q", source, translated)
		}
	}
	if TextIn("zh-Hans", "Settings") != "设置" || TextIn("en", "Settings") != "Settings" {
		t.Fatal("catalog lookup does not follow the requested language")
	}
	if TextIn("zh-Hans", "Unrecognized user content") != "Unrecognized user content" {
		t.Fatal("unknown text changed")
	}
}

func TestCatalogGenCoversAllCatalogKeys(t *testing.T) {
	var en map[string]json.RawMessage
	data, err := fs.ReadFile(files, "en.json")
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(data, &en); err != nil {
		t.Fatal(err)
	}
	gen, err := os.ReadFile("catalog_gen.go")
	if err != nil {
		t.Fatal(err)
	}
	text := string(gen)
	for key := range en {
		if strings.HasPrefix(key, "@") {
			continue
		}
		if !strings.Contains(text, `"`+key+`"`) {
			t.Errorf("locales/catalog_gen.go is out of date: missing key %q (run `go tool mygo generate`)", key)
		}
	}
}

func TestSourceKeysDeterministicAndConsistent(t *testing.T) {
	var en map[string]json.RawMessage
	data, err := fs.ReadFile(files, "en.json")
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(data, &en); err != nil {
		t.Fatal(err)
	}
	names := make([]string, 0, len(en))
	for key := range en {
		if len(key) > 0 && key[0] != '@' {
			names = append(names, key)
		}
	}
	slices.Sort(names)

	bySource := map[string][]string{}
	for _, key := range names {
		src := Catalog.Format("en", key, nil)
		bySource[src] = append(bySource[src], key)
	}

	got := sourceKeys()
	for src, keys := range bySource {
		if got[src] != keys[0] {
			t.Errorf("sourceKeys[%q] = %q, want deterministic first key %q", src, got[src], keys[0])
		}
		if len(keys) > 1 {
			wantZH := Catalog.Format("zh-Hans", keys[0], nil)
			for _, other := range keys[1:] {
				if zh := Catalog.Format("zh-Hans", other, nil); zh != wantZH {
					t.Errorf("duplicate English source %q has conflicting zh-Hans translations: %s=%q vs %s=%q", src, keys[0], wantZH, other, zh)
				}
			}
		}
	}

	for source, want := range map[string]string{
		"Review":    "审查",
		"Checking…": "检测中…",
		"API key":   "API Key",
	} {
		if got := TextIn("zh-Hans", source); got != want {
			t.Errorf("TextIn(zh-Hans, %q) = %q, want %q", source, got, want)
		}
	}
}
