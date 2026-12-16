package artifact

import "fmt"

// RequirementChanges is the difference in requested packages between a
// version's pixi.toml and its base's: what a refused push shows as "what
// changed" (MissingVersion.Added, Removed and Changed in the client SDK).
// The lists are never nil, so they encode as [] in JSON.
//
// Each entry is one line of display text. Conda and PyPI packages share
// the lists, conda packages first, then PyPI packages, each sorted by
// normalized name (not in the order of the pixi.toml, which
// Manifest.Dependencies keeps):
//
//   - Added and Removed: the name, then the Spec when it is not empty,
//     as "seaborn" or "numpy >=2".
//   - Changed: the name, the old Spec, " -> " and the new Spec, with "*"
//     for an empty Spec, as "numpy >=1.26 -> >=2" or "pandas * -> <3".
//
// A PyPI package ends in " (pypi)", as "requests >=2.31 (pypi)", so it
// cannot be mistaken for a conda package of the same name. A caller adds
// its own "+" or "-".
type RequirementChanges struct {
	Added   []string `json:"added"`
	Removed []string `json:"removed"`
	Changed []string `json:"changed"`
}

// Empty reports whether nothing changed.
func (c RequirementChanges) Empty() bool {
	return len(c.Added) == 0 && len(c.Removed) == 0 && len(c.Changed) == 0
}

// DiffRequirements compares the requested packages of the default feature
// (Manifest.Dependencies) of two pixi.toml contents: base, the version's
// base, and next, the version. An empty base means the version has no
// base, its project's first version, and every requested package is added.
// A package is the same in both when its kind and its normalized name
// match (PyPI names as PEP 503 normalizes them); it has changed when its
// Spec differs. Other features, per-platform dependencies and the rest of
// UnreadTables are not compared.
//
// It returns an error wrapping ErrInvalid when either manifest does not
// parse.
//
// The lines are rendered from the structured diff Compare returns
// (RequestedDiff's Added, Removed and Changed), so the two never disagree.
func DiffRequirements(base, next string) (RequirementChanges, error) {
	changes := RequirementChanges{Added: []string{}, Removed: []string{}, Changed: []string{}}
	nextManifest, err := ParseManifest(next)
	if err != nil {
		return changes, err
	}
	var before []Requirement
	if base != "" {
		baseManifest, err := ParseManifest(base)
		if err != nil {
			return changes, fmt.Errorf("base: %w", err)
		}
		before = baseManifest.Dependencies
	}
	diff := diffRequirements(before, nextManifest.Dependencies)
	for _, c := range diff.Added {
		changes.Added = append(changes.Added, requirementLine(*c.To))
	}
	for _, c := range diff.Removed {
		changes.Removed = append(changes.Removed, requirementLine(*c.Base))
	}
	for _, c := range diff.Changed {
		changes.Changed = append(changes.Changed, changeLine(*c.Base, *c.To))
	}
	return changes, nil
}

// RequirementChange is one requested package that differs between the two
// sides of a comparison: added (Base is nil), removed (To is nil) or given
// another requirement (both are set, and their Spec differs).
type RequirementChange struct {
	// Name is the package name as the "to" side writes it, or as the base
	// writes it when the package was removed.
	Name string      `json:"name"`
	Kind PackageKind `json:"kind"`
	// Base and To are the requirement on each side, null on the side that
	// does not request the package. Spec is the one-line form.
	Base *Requirement `json:"base"`
	To   *Requirement `json:"to"`
}

// requirementDiff is the structured difference of two lists of requested
// packages: what RequestedDiff and DiffRequirements report. Each list is
// sorted by normalized name, conda packages first (sortedByName). The
// lists are never nil.
type requirementDiff struct {
	Added, Removed, Changed []RequirementChange
	Unchanged               int
}

// diffRequirements compares the requested packages of a base (before) and
// a "to" side (after). A package is the same on both sides when its kind
// and its normalized name match (requirementKey); it has changed when its
// Spec differs. Both sides are sorted by normalized name first
// (sortedByName), whatever order the caller passes them in, as
// Manifest.Dependencies keeps the order of the pixi.toml: Added and
// Changed then follow the sorted after, Removed the sorted before, so
// each list is sorted the same way.
func diffRequirements(before, after []Requirement) requirementDiff {
	before, after = sortedByName(before), sortedByName(after)
	d := requirementDiff{Added: []RequirementChange{}, Removed: []RequirementChange{}, Changed: []RequirementChange{}}
	old := make(map[requirementKey]Requirement, len(before))
	for _, r := range before {
		old[r.key()] = r
	}
	current := make(map[requirementKey]bool, len(after))
	for _, r := range after {
		current[r.key()] = true
		was, ok := old[r.key()]
		switch {
		case !ok:
			d.Added = append(d.Added, RequirementChange{Name: r.Name, Kind: r.Kind, To: &r})
		case was.Spec != r.Spec:
			d.Changed = append(d.Changed, RequirementChange{Name: r.Name, Kind: r.Kind, Base: &was, To: &r})
		default:
			d.Unchanged++
		}
	}
	for _, r := range before {
		if !current[r.key()] {
			d.Removed = append(d.Removed, RequirementChange{Name: r.Name, Kind: r.Kind, Base: &r})
		}
	}
	return d
}

// requirementLine is the Added or Removed text of r.
func requirementLine(r Requirement) string {
	s := r.Name
	if r.Spec != "" {
		s += " " + r.Spec
	}
	return s + kindSuffix(r.Kind)
}

// changeLine is the Changed text of a package that went from was to now.
func changeLine(was, now Requirement) string {
	return now.Name + " " + specOrAny(was.Spec) + " -> " + specOrAny(now.Spec) + kindSuffix(now.Kind)
}

func specOrAny(spec string) string {
	if spec == "" {
		return "*"
	}
	return spec
}

func kindSuffix(kind PackageKind) string {
	if kind == KindPyPI {
		return " (pypi)"
	}
	return ""
}
