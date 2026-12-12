package artifact

import "fmt"

// RequirementChanges is the difference in requested packages between a
// version's pixi.toml and its base's: what a refused push shows as "what
// changed" (MissingVersion.Added, Removed and Changed in the client SDK).
// The lists are never nil, so they encode as [] in JSON.
//
// Each entry is one line of display text. Conda and PyPI packages share
// the lists, conda packages first, then PyPI packages, each sorted by
// normalized name as in Manifest.Dependencies:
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
	old := make(map[requirementKey]Requirement, len(before))
	for _, r := range before {
		old[r.key()] = r
	}
	// Both lists are sorted the same way (sortRequirements), so the
	// output is too: walk next for added and changed, before for removed.
	current := make(map[requirementKey]bool, len(nextManifest.Dependencies))
	for _, r := range nextManifest.Dependencies {
		current[r.key()] = true
		was, ok := old[r.key()]
		switch {
		case !ok:
			changes.Added = append(changes.Added, requirementLine(r))
		case was.Spec != r.Spec:
			changes.Changed = append(changes.Changed, changeLine(was, r))
		}
	}
	for _, r := range before {
		if !current[r.key()] {
			changes.Removed = append(changes.Removed, requirementLine(r))
		}
	}
	return changes, nil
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
