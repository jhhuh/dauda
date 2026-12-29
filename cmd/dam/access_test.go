package main

import (
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
)

// Each row indexes the CLI flags, each column the preset. A dash means
// rejection. Other cells are the exact expected output masks from Lean.
func policyTable(t *testing.T, file string, rows, columns int) [][]int {
	t.Helper()
	data, err := os.ReadFile(filepath.Join("testdata", file))
	if err != nil {
		t.Fatal(err)
	}
	table := make([][]int, 0, rows)
	for line := range strings.Lines(string(data)) {
		cells := strings.Fields(line)
		if len(cells) != columns {
			t.Fatalf("%s row %d has %d columns, want %d", file, len(table), len(cells), columns)
		}
		row := make([]int, columns)
		for col, text := range cells {
			if text == "-" && file == "access.txt" {
				row[col] = -1
				continue
			}
			n, err := strconv.Atoi(text)
			if err != nil || n < 0 || n >= columns {
				t.Fatalf("%s row %d column %d: invalid result %q", file, len(table), col, text)
			}
			row[col] = n
		}
		table = append(table, row)
	}
	if len(table) != rows {
		t.Fatalf("%s has %d rows, want %d", file, len(table), rows)
	}
	return table
}

// Keep these name-to-bit assignments independent of the production flag
// bindings. See policy/Generate.lean for the reference format.
func accessFromMasks(f, g int) accessRequest {
	return accessRequest{
		accessFlags: accessFlags{
			private: f&1 != 0, noNet: f&2 != 0, nix: f&4 != 0, ssh: f&8 != 0,
			display: f&16 != 0, audio: f&32 != 0,
		},
		localGrants: localGrants{
			git: g&1 != 0, gh: g&2 != 0, ghConfig: g&4 != 0, gpu: g&8 != 0,
		},
	}
}

func matchesPlan(got accessRequest, err error, flags, local int) bool {
	if flags < 0 {
		return err == errStateConflict || err == errNetworkConflict
	}
	return err == nil && got == accessFromMasks(flags, local)
}

// Dauda.tables_exact proves that the two smaller Lean tables describe
// every complete launch. Exercise the full product against the Go planner.
func TestPolicyAllCombinations(t *testing.T) {
	flags := policyTable(t, "access.txt", 256, 64)
	local := policyTable(t, "local_grants.txt", 16, 16)
	allowed := 0
	for row, outcomes := range flags {
		forced, host := row&64 != 0, row&128 != 0
		for col, wantFlags := range outcomes {
			for x, extras := range local {
				cli := accessFromMasks(row, x)
				parsed, parseErr := cli.plan(accessRequest{}, forced, host)
				for y, wantExtra := range extras {
					extra := accessFromMasks(col, y)
					got, err := cli.plan(extra, forced, host)
					if !matchesPlan(got, err, wantFlags, wantExtra) {
						t.Fatalf("CLI (%d,%d) preset (%d,%d): got %+v, %v, want masks (%d,%d)", row, x, col, y, got, err, wantFlags, wantExtra)
					}
					// Replay the three validation points from Dauda.staged_exact.
					staged, stageErr := parsed, parseErr
					if stageErr == nil {
						staged, stageErr = staged.plan(extra, forced, host)
					}
					if stageErr == nil {
						staged, stageErr = staged.plan(accessRequest{}, forced, host)
					}
					if !matchesPlan(staged, stageErr, wantFlags, wantExtra) {
						t.Fatalf("staged CLI (%d,%d) preset (%d,%d): got %+v, %v, want masks (%d,%d)", row, x, col, y, staged, stageErr, wantFlags, wantExtra)
					}
					if err == nil {
						allowed++
					}
				}
			}
		}
	}
	total := 256 * 64 * 16 * 16
	t.Logf("%d direct and staged plans matched Lean: %d allowed, %d denied", total, allowed, total-allowed)
}

func grantNames(flags, local int) []string {
	var names []string
	mask := (flags>>2)&15 | local<<4
	for i, name := range []string{"nix", "ssh-agent", "display", "audio", "git", "gh-token", "gh-config", "gpu"} {
		if mask&(1<<i) != 0 {
			names = append(names, name)
		}
	}
	return names
}

// Keep new fixed grants from bypassing the model. Every combination should
// also be visible by name when dam records a new instance.
func TestPolicyGrantNames(t *testing.T) {
	var r accessRequest
	if got, want := len(r.grantFlags()), len(grantNames(63, 15)); got != want {
		t.Fatalf("%d grant bindings, policy covers %d", got, want)
	}
	for f := 0; f < 64; f += 4 {
		for g := range 16 {
			o := options{accessRequest: accessFromMasks(f, g)}
			got, want := o.grants(), grantNames(f, g)
			slices.Sort(got)
			slices.Sort(want)
			if !slices.Equal(got, want) {
				t.Fatalf("masks (%d,%d): recorded %q, want %q", f, g, got, want)
			}
		}
	}
}

// Replay the individual matrices through the real flag parser and JSON
// preset reader. No package is fetched and no host capability is opened.
func TestPolicyLaunchInputs(t *testing.T) {
	p, project, file := presetFixture(t)
	save := offline
	defer func() { offline = save }()
	for _, tc := range []struct {
		file          string
		rows, columns int
	}{
		{"access.txt", 256, 64}, {"local_grants.txt", 16, 16},
	} {
		table := policyTable(t, tc.file, tc.rows, tc.columns)
		parts := func(mask int) (int, int) {
			if tc.file == "access.txt" || mask < 0 {
				return mask, 0
			}
			return 0, mask
		}
		for col := range tc.columns {
			pf, pg := parts(col)
			conf := preset{Schema: 1, Private: pf&1 != 0, NoNetwork: pf&2 != 0, Grants: grantNames(pf, pg)}
			if err := writeJSON(file, conf); err != nil {
				t.Fatal(err)
			}
			for row, outcomes := range table {
				f, g := parts(row)
				offline = strconv.FormatBool(f&64 != 0)
				args := []string{"--preset", "work"}
				if f&1 != 0 {
					args = append(args, "--private")
				}
				if f&2 != 0 {
					args = append(args, "--no-network")
				}
				if f&128 != 0 {
					args = append(args, "--host-state")
				}
				for _, name := range grantNames(f, g) {
					args = append(args, "--"+name)
				}
				o, err := parseLaunch("opencode2", args)
				if err == nil {
					o.project = project
					err = p.applyPreset(&o, o.preset)
				}
				wantF, wantG := parts(outcomes[col])
				if !matchesPlan(o.accessRequest, err, wantF, wantG) {
					t.Fatalf("%s row %d column %d: args %q preset %+v forced %s: got %+v, %v, want (%d,%d)", tc.file, row, col, args, conf, offline, o.accessRequest, err, wantF, wantG)
				}
			}
		}
		t.Logf("%s: %d CLI/preset cases matched", tc.file, tc.rows*tc.columns)
	}
}
