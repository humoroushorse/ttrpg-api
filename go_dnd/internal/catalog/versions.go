package catalog

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"

	"github.com/jackc/pgx/v5"

	"github.com/humoroushorse/go_dnd/internal/grid"
	"github.com/humoroushorse/go_dnd/internal/httpx"
	"github.com/humoroushorse/go_dnd/internal/table"
)

// Rows with the same version_key are versions of one entry (the 2014 and 2024 Fireball).
// py_dnd's features/catalog/versions.py keeps the same rules.

// VersionKeyOf is the key a new row gets: its slug without hyphens, so bigbys-hand and bigby-s-hand match.
func VersionKeyOf(slug string) string { return strings.ReplaceAll(slug, "-", "") }

// VersionKey is the version_key column every catalog table has. Left out, it comes from the slug;
// the ETL sets it to tie a renamed reprint to its original.
var VersionKey = table.Col{Name: "version_key", Type: table.Text, DefaultFrom: func(r table.Record) string {
	slug, _ := r["slug"].(string)
	return VersionKeyOf(slug)
}}

// sameEntry: rows sharing the version key of the live row whose slug matches (hyphens ignored).
func sameEntry(tableName string, arg func(any) string, slug string) string {
	return fmt.Sprintf(`t.version_key IN (SELECT k.version_key FROM %s k
WHERE k.deleted_at IS NULL AND replace(k.slug, '-', '') = %s)`, tableName, arg(VersionKeyOf(slug)))
}

// versionOrder: official before homebrew and Unearthed Arcana, then the newest edition; the source
// name keeps it stable. The first version is the one a page shows by default.
var versionOrder = []string{"t.is_homebrew", "t.is_unearthed_arcana", "t.dnd_version_year DESC", "s.name"}

// versionFields are what a version switcher shows.
const versionFields = "slug,name,dnd_version_year,is_unearthed_arcana,is_homebrew,source"

type version struct {
	ID     string `json:"id"`
	Name   string `json:"name"`
	Year   int    `json:"dnd_version_year"`
	Source struct {
		Slug      string `json:"slug"`
		NameShort string `json:"name_short"`
	} `json:"source"`
}

// pickVersion is the first version in that source and edition (either may be nil), or -1.
func pickVersion(versions []version, source *string, edition *int) int {
	for i, v := range versions {
		if (source == nil || v.Source.Slug == *source) && (edition == nil || v.Year == *edition) {
			return i
		}
	}
	return -1
}

func joinWords(words []string) string {
	if len(words) == 1 {
		return words[0]
	}
	return strings.Join(words[:len(words)-1], ", ") + " and " + words[len(words)-1]
}

// missingMessage says why no version matched ?source= / ?edition=, and where the entry is instead.
// sourceShort is "" when no ?source= was given.
func missingMessage(versions []version, sourceShort string, edition *int) string {
	name := versions[0].Name
	var why string
	switch {
	case sourceShort != "" && edition != nil:
		why = fmt.Sprintf("%s has no %d version in %s.", name, *edition, sourceShort)
	case sourceShort != "":
		why = fmt.Sprintf("%s isn't in %s.", name, sourceShort)
	default:
		why = fmt.Sprintf("%s has no %d version.", name, *edition)
	}
	places := make([]string, len(versions))
	for i, v := range versions {
		places[i] = fmt.Sprintf("%s (%d)", v.Source.NameShort, v.Year)
	}
	return fmt.Sprintf("%s It's in %s.", why, joinWords(places))
}

// Versions is GET /versions/{slug}: the version to show and every version of it, in versionOrder.
// A ?source= or ?edition= that matches no version is a 404 that says why.
func (h *Handler) Versions(w http.ResponseWriter, r *http.Request, e Entity, slug string, source *string, edition *int) {
	ctx := r.Context()
	t := e.Table
	fields, err := t.ParseFields(versionFields)
	if err != nil {
		httpx.WriteError(w, r, err)
		return
	}
	args := &grid.Args{}
	q := table.ListQuery{Fields: fields, Args: args, Grid: grid.Query{OrderBy: versionOrder},
		Where: []string{sameEntry(t.Name, args.Add, slug)}}
	rows, _, err := t.Page(ctx, h.replica, q)
	if err != nil {
		httpx.WriteError(w, r, err)
		return
	}
	if len(rows) == 0 {
		httpx.WriteError(w, r, httpx.NotFound(`No %s called "%s".`, t.Label, slug))
		return
	}
	versions := make([]version, len(rows))
	for i, row := range rows {
		if err := json.Unmarshal(row, &versions[i]); err != nil {
			httpx.WriteError(w, r, err)
			return
		}
	}
	picked := pickVersion(versions, source, edition)
	if picked < 0 {
		httpx.WriteError(w, r, h.whyMissing(r, versions, source, edition))
		return
	}
	entry, err := t.Get(ctx, h.replica, t.Fields(), "t.id = $1", versions[picked].ID)
	if err == nil && entry == nil {
		err = httpx.NotFound("%s %s not found", capitalize(t.Label), versions[picked].ID) // deleted in between
	}
	if err != nil {
		httpx.WriteError(w, r, err)
		return
	}
	body := append([]byte(`{"entry":`), entry...)
	body = append(append(append(body, `,"versions":[`...), joinJSON(rows)...), "]}"...)
	httpx.WriteRaw(w, http.StatusOK, body)
}

// whyMissing is the 404 when ?source= / ?edition= matched no version.
func (h *Handler) whyMissing(r *http.Request, versions []version, source *string, edition *int) error {
	if source == nil {
		return httpx.NotFound("%s", missingMessage(versions, "", edition))
	}
	var short string
	err := h.replica.QueryRow(r.Context(),
		"SELECT name_short FROM dnd.source WHERE slug = $1 AND deleted_at IS NULL", *source).Scan(&short)
	switch {
	case errors.Is(err, pgx.ErrNoRows):
		return httpx.NotFound(`No source called "%s".`, *source)
	case err != nil:
		return err
	}
	return httpx.NotFound("%s", missingMessage(versions, short, edition))
}
