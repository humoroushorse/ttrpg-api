package catalog

import (
	"strings"
	"testing"

	"github.com/humoroushorse/go_dnd/internal/table"
)

func testVersion(id, sourceSlug, short string, year int) version {
	v := version{ID: id, Name: "Fireball", Year: year}
	v.Source.Slug, v.Source.NameShort = sourceSlug, short
	return v
}

// in versionOrder, as the query returns them
var fireballs = []version{
	testVersion("a", "phb_2024", "PHB", 2024),
	testVersion("b", "phb", "PHB", 2014),
	testVersion("c", "srd", "SRD", 2014),
}

func TestPickVersion(t *testing.T) {
	text := func(s string) *string { return &s }
	year := func(y int) *int { return &y }
	for _, c := range []struct {
		name    string
		source  *string
		edition *int
		want    int
	}{
		{"default is the first", nil, nil, 0},
		{"source", text("phb"), nil, 1},
		{"edition takes the first of that year", nil, year(2014), 1},
		{"source and edition", text("srd"), year(2014), 2},
		{"source in another edition", text("phb"), year(2024), -1},
		{"unknown source", text("xgte"), nil, -1},
		{"no such edition", nil, year(2030), -1},
	} {
		if got := pickVersion(fireballs, c.source, c.edition); got != c.want {
			t.Errorf("%s: picked %d, want %d", c.name, got, c.want)
		}
	}
}

func TestMissingMessage(t *testing.T) {
	year := 2030
	places := "It's in PHB (2024), PHB (2014) and SRD (2014)."
	for _, c := range []struct {
		short   string
		edition *int
		want    string
	}{
		{"XGtE", nil, "Fireball isn't in XGtE. " + places},
		{"", &year, "Fireball has no 2030 version. " + places},
		{"PHB", &year, "Fireball has no 2030 version in PHB. " + places},
	} {
		if got := missingMessage(fireballs, c.short, c.edition); got != c.want {
			t.Errorf("got %q, want %q", got, c.want)
		}
	}
	if got := missingMessage(fireballs[:1], "XGtE", nil); !strings.HasSuffix(got, "It's in PHB (2024).") {
		t.Errorf("one version: got %q", got)
	}
}

func TestVersionKeyDefault(t *testing.T) {
	cols := []table.Col{
		{Name: "slug", Type: table.Text, Required: true},
		VersionKey,
	}
	slugTable := (&table.Table{Name: "dnd.test", Label: "test", Key: []string{"slug"}, Order: "t.slug", Cols: cols}).Init()
	for _, c := range []struct {
		doc  map[string]any
		want string
	}{
		{map[string]any{"slug": "bigby-s-hand"}, "bigbyshand"},
		{map[string]any{"slug": "bigby-s-hand", "version_key": ""}, "bigbyshand"},
		{map[string]any{"slug": "monk_four-elements", "version_key": "monk_warrioroftheelements"}, "monk_warrioroftheelements"},
	} {
		record, err := slugTable.Normalize(c.doc, table.Full, true)
		if err != nil {
			t.Fatal(err)
		}
		if record["version_key"] != c.want {
			t.Errorf("%v: version_key %v, want %s", c.doc, record["version_key"], c.want)
		}
	}
	patch, err := slugTable.Normalize(map[string]any{"slug": "fireball"}, table.Patch, true)
	if err != nil {
		t.Fatal(err)
	}
	if _, set := patch["version_key"]; set {
		t.Errorf("a patch that changes the slug changed version_key: %v", patch)
	}
}

func TestListQueryVersionsOf(t *testing.T) {
	cols := []table.Col{{Name: "slug", Type: table.Text}, {Name: "name", Type: table.Text}, VersionKey}
	e := Entity{Table: (&table.Table{Name: "dnd.test", Label: "test", Key: []string{"slug"}, Order: "t.slug", Cols: cols}).Init()}
	slug := "bigbys-hand"
	q, err := e.ListQuery(Params{VersionsOf: &slug})
	if err != nil {
		t.Fatal(err)
	}
	if q.Filters["versions_of"] != slug {
		t.Errorf("filters: %v", q.Filters)
	}
	if len(q.Where) != 1 || !strings.Contains(q.Where[0], "FROM dnd.test k") {
		t.Errorf("where: %v", q.Where)
	}
	if got := q.Args.Values[len(q.Args.Values)-1]; got != "bigbyshand" {
		t.Errorf("bound %v, want the slug without hyphens", got)
	}
	if q, _ = e.ListQuery(Params{}); len(q.Where) != 0 {
		t.Errorf("no versions_of: where %v", q.Where)
	}
}
