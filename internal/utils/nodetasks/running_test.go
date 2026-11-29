package nodetasks

import (
	"reflect"
	"testing"
)

func TestParseIDsHandlesAllShapes(t *testing.T) {
	cases := []struct {
		name string
		in   string
		want []string
	}{
		{"empty", "", []string{}},
		{"single", "6b0be0b8c3ba5db054705d88", []string{"6b0be0b8c3ba5db054705d88"}},
		{"csv", "a1,b2", []string{"a1", "b2"}},
		{"csv with spaces", " a1 , b2 , ", []string{"a1", "b2"}},
		{"dupe", "a1,a1,b2", []string{"a1", "b2"}},
		{"newline", "a1\nb2", []string{"a1", "b2"}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := ParseIDs(c.in); !reflect.DeepEqual(got, c.want) {
				t.Fatalf("ParseIDs(%q)=%v want %v", c.in, got, c.want)
			}
		})
	}
}

func TestKeysAreNamespaced(t *testing.T) {
	if got := SetKey("node-jp-01"); got != "node:node-jp-01:runningTasks" {
		t.Fatalf("SetKey=%q", got)
	}
	if got := LegacyKey("node-jp-01"); got != "node:node-jp-01:currentTask" {
		t.Fatalf("LegacyKey=%q", got)
	}
}