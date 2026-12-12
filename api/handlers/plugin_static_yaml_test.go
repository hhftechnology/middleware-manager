package handlers

import (
	"strings"
	"testing"

	"gopkg.in/yaml.v3"
)

const commentedStatic = `# Static configuration for the stack.
api:
  insecure: true # local only
  dashboard: true

entryPoints:
  websecure:
    address: ":443"

experimental:
  # plugins Traefik downloads
  plugins:
    badger:
      moduleName: "github.com/fosrl/badger"
      version: "v1.2.0"
`

func decodeMap(t *testing.T, data []byte) map[string]interface{} {
	t.Helper()
	var m map[string]interface{}
	if err := yaml.Unmarshal(data, &m); err != nil {
		t.Fatalf("output is not valid YAML: %v\n%s", err, data)
	}
	return m
}

func TestMarshalStaticConfigKeepsCommentsAndOrderOnInstall(t *testing.T) {
	cfg := decodeMap(t, []byte(commentedStatic))
	plugins := cfg["experimental"].(map[string]interface{})["plugins"].(map[string]interface{})
	plugins["geoblock"] = map[string]interface{}{"moduleName": "github.com/PascalMinder/geoblock", "version": "v0.3.3"}

	out, err := marshalStaticConfig([]byte(commentedStatic), cfg)
	if err != nil {
		t.Fatal(err)
	}
	text := string(out)
	for _, want := range []string{"# Static configuration for the stack.", "# local only", "# plugins Traefik downloads", `":443"`, `"v1.2.0"`} {
		if !strings.Contains(text, want) {
			t.Errorf("output lost %q:\n%s", want, text)
		}
	}
	if strings.Index(text, "api:") > strings.Index(text, "entryPoints:") || strings.Index(text, "entryPoints:") > strings.Index(text, "experimental:") {
		t.Errorf("top-level keys were reordered:\n%s", text)
	}
	if strings.Index(text, "badger:") > strings.Index(text, "geoblock:") {
		t.Errorf("a new plugin should follow the existing ones:\n%s", text)
	}
	got := decodeMap(t, out)
	if v := got["experimental"].(map[string]interface{})["plugins"].(map[string]interface{})["geoblock"]; v == nil {
		t.Errorf("geoblock was not written:\n%s", text)
	}
}

func TestMarshalStaticConfigRemovesOnlyTheGoneKey(t *testing.T) {
	cfg := decodeMap(t, []byte(commentedStatic))
	delete(cfg["experimental"].(map[string]interface{})["plugins"].(map[string]interface{}), "badger")

	out, err := marshalStaticConfig([]byte(commentedStatic), cfg)
	if err != nil {
		t.Fatal(err)
	}
	text := string(out)
	if strings.Contains(text, "badger") {
		t.Errorf("removed plugin still present:\n%s", text)
	}
	if !strings.Contains(text, "# local only") || !strings.Contains(text, "dashboard: true") {
		t.Errorf("unrelated content changed:\n%s", text)
	}
}

func TestMarshalStaticConfigReplacesAChangedValueKeepingItsComment(t *testing.T) {
	cfg := decodeMap(t, []byte(commentedStatic))
	cfg["api"].(map[string]interface{})["insecure"] = false

	out, err := marshalStaticConfig([]byte(commentedStatic), cfg)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(out), "insecure: false # local only") {
		t.Errorf("changed value or its comment wrong:\n%s", out)
	}
}

func TestMarshalStaticConfigFallsBackWhenTheOriginalIsNotAMapping(t *testing.T) {
	cfg := map[string]interface{}{"experimental": map[string]interface{}{"plugins": map[string]interface{}{}}}
	for _, original := range []string{"", "- a list\n", "key: [unclosed\n"} {
		out, err := marshalStaticConfig([]byte(original), cfg)
		if err != nil {
			t.Fatalf("original %q: %v", original, err)
		}
		if got := decodeMap(t, out); got["experimental"] == nil {
			t.Errorf("original %q: output missing the configuration:\n%s", original, out)
		}
	}
}

func TestMergeNodeHandlesTypeChangesAndDuplicates(t *testing.T) {
	src := "a: 1\nb:\n  c: 2\nb: 3\nd: [1, 2]\n"
	var doc yaml.Node
	if err := yaml.Unmarshal([]byte(src), &doc); err != nil {
		t.Fatal(err)
	}
	want := map[string]interface{}{"a": map[string]interface{}{"x": 1}, "b": map[string]interface{}{"c": 2}, "d": []interface{}{1, 2}}
	if err := mergeNode(doc.Content[0], want); err != nil {
		t.Fatal(err)
	}
	out, err := encodeYAML(&doc)
	if err != nil {
		t.Fatal(err)
	}
	got := decodeMap(t, out)
	if got["a"].(map[string]interface{})["x"] != 1 || got["b"].(map[string]interface{})["c"] != 2 || strings.Count(string(out), "b:") != 1 {
		t.Errorf("unexpected merge result:\n%s", out)
	}
}

func TestMarshalStaticConfigRoundTripIsByteIdentical(t *testing.T) {
	cfg := decodeMap(t, []byte(commentedStatic))
	out, err := marshalStaticConfig([]byte(commentedStatic), cfg)
	if err != nil {
		t.Fatal(err)
	}
	if string(out) != commentedStatic {
		t.Errorf("an unchanged configuration was not written back as it was:\n%s", out)
	}
}

func TestRestoreBlankLinesSkipsLinesThatMovedOrChanged(t *testing.T) {
	original := "a: 1\n\nb: 2\n\nc: 3\n"
	rendered := "a: 1\nc: 3\nb: 9\n"
	if got := string(restoreBlankLines([]byte(original), []byte(rendered))); got != "a: 1\n\nc: 3\nb: 9\n" {
		t.Errorf("got %q", got)
	}
}
