// Package skillimport imports a licence-clean, curated subset of an external skill
// library (redcat's) into this repo's skills/ tree.
//
// The safety is the point: a skill is imported ONLY when its upstream repo's
// detected licence is on the allowlist. Unknown / no-licence and noncommercial
// (PolyForm-NC) repos are excluded — an absent licence is not a grant, and a
// noncommercial licence is incompatible with this AGPL-3.0 repo. These files are
// agent instruction text, so importing them is also a prompt-injection surface;
// only allowlisted-licence, curated, provenance-stamped files are copied.
package skillimport

import (
	"encoding/csv"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

// ManifestRow is one row of MANIFEST.tsv (the columns this package needs).
type ManifestRow struct {
	Category      string
	Skill         string
	Repo          string
	Tier          string
	CollectionDir string
}

// Import is one skill selected for copying.
type Import struct {
	Category      string
	Skill         string
	Repo          string
	Licence       string
	Tier          string
	CollectionDir string // relative to the library root
}

// Allowlist is the set of licences that may be imported.
type Allowlist map[string]bool

// Select filters the manifest to allowlisted-licence skills, applies the per-tier
// cap (nil = no cap; a tier absent from the map = uncapped, a cap of 0 = drop),
// and returns them sorted deterministically by (category, skill).
func Select(manifest []ManifestRow, licences map[string]string, allow Allowlist, tierCap map[string]int) []Import {
	var out []Import
	for _, m := range manifest {
		lic := licences[m.Repo]
		if !allow[lic] {
			continue // unknown / noncommercial / not-allowlisted
		}
		if tierCap != nil {
			if cap, ok := tierCap[m.Tier]; ok && cap == 0 {
				continue
			}
		}
		out = append(out, Import{
			Category:      m.Category,
			Skill:         m.Skill,
			Repo:          m.Repo,
			Licence:       lic,
			Tier:          m.Tier,
			CollectionDir: m.CollectionDir,
		})
	}
	sort.SliceStable(out, func(i, j int) bool {
		if out[i].Category != out[j].Category {
			return out[i].Category < out[j].Category
		}
		return out[i].Skill < out[j].Skill
	})
	if tierCap != nil {
		counts := map[string]int{}
		var kept []Import
		for _, im := range out {
			if cap, ok := tierCap[im.Tier]; ok && cap > 0 {
				if counts[im.Tier] >= cap {
					continue
				}
			}
			counts[im.Tier]++
			kept = append(kept, im)
		}
		out = kept
	}
	return out
}

// ReadManifest parses a redcat MANIFEST.tsv.
func ReadManifest(path string) ([]ManifestRow, error) {
	rows, err := readTSV(path)
	if err != nil {
		return nil, err
	}
	var out []ManifestRow
	for _, r := range rows {
		if len(r) < 11 {
			continue
		}
		out = append(out, ManifestRow{Category: r[0], Skill: r[2], Repo: r[3], Tier: r[9], CollectionDir: r[10]})
	}
	return out, nil
}

// ReadLicences parses a redcat LICENSES.tsv into repo -> detected_license.
func ReadLicences(path string) (map[string]string, error) {
	rows, err := readTSV(path)
	if err != nil {
		return nil, err
	}
	out := map[string]string{}
	for _, r := range rows {
		if len(r) < 5 {
			continue
		}
		out[r[0]] = strings.TrimSpace(r[4])
	}
	return out, nil
}

func readTSV(path string) ([][]string, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	c := csv.NewReader(f)
	c.Comma = '\t'
	c.FieldsPerRecord = -1
	c.LazyQuotes = true
	all, err := c.ReadAll()
	if err != nil {
		return nil, err
	}
	if len(all) > 0 {
		all = all[1:] // drop header
	}
	return all, nil
}

// Copy copies each selected skill's SKILL.md into dstRoot/<slug>/SKILL.md, with a
// provenance header appended. It is idempotent: re-running overwrites the same
// files. A skill whose source SKILL.md is missing is skipped and reported, never
// copied broken. Returns the number copied and a list of skips.
func Copy(libRoot, dstRoot string, imports []Import) (copied int, skipped []string, err error) {
	for _, im := range imports {
		src := filepath.Join(libRoot, im.CollectionDir, "SKILL.md")
		data, rerr := os.ReadFile(src)
		if rerr != nil {
			skipped = append(skipped, im.Skill+": source missing")
			continue
		}
		if !strings.HasPrefix(strings.TrimSpace(string(data)), "---") {
			skipped = append(skipped, im.Skill+": no frontmatter")
			continue
		}
		slug := slug(im.CollectionDir)
		dst := filepath.Join(dstRoot, slug)
		if mkErr := os.MkdirAll(dst, 0o755); mkErr != nil {
			return copied, skipped, mkErr
		}
		body := string(data) + fmt.Sprintf("\n<!-- imported from %s (%s) -->\n", im.Repo, im.Licence)
		if wErr := os.WriteFile(filepath.Join(dst, "SKILL.md"), []byte(body), 0o644); wErr != nil {
			return copied, skipped, wErr
		}
		copied++
	}
	return copied, skipped, nil
}

func slug(dir string) string {
	return strings.ReplaceAll(strings.Trim(dir, "/"), "/", "--")
}
