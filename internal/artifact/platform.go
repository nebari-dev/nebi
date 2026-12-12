package artifact

import (
	"fmt"
	"slices"
	"strconv"
	"strings"
)

// readPlatforms returns the names of the workspace platforms. pixi takes an
// entry of [workspace].platforms in two forms, and the name of each is what
// `pixi workspace platform list` shows and pixi.lock records:
//
//   - a string, a conda subdir such as "linux-64": the name is the string;
//   - a table describing a workspace platform, a subdir with virtual
//     packages, such as { subdir = "linux-64", cuda = "12" } (`platform`
//     is the older spelling of `subdir`, the only one pixi 0.82.1 takes):
//     the name is its `name` key when it has one, and otherwise the name
//     pixi derives from it (see derivedPlatformName).
//
// It returns ErrInvalid for what pixi also refuses: platforms that is not a
// list, an entry that is neither a string nor a table, a table with neither
// a name nor a subdir, and a key of a table that is not of a type pixi
// takes.
func readPlatforms(raw any) ([]string, error) {
	platforms := []string{}
	if raw == nil {
		return platforms, nil
	}
	list, ok := raw.([]any)
	if !ok {
		return nil, fmt.Errorf("%w: platforms must be a list", ErrInvalid)
	}
	for i, item := range list {
		name, err := platformName(item)
		if err != nil {
			return nil, fmt.Errorf("%w: platform %d: %v", ErrInvalid, i+1, err)
		}
		platforms = append(platforms, name)
	}
	return platforms, nil
}

func platformName(item any) (string, error) {
	switch v := item.(type) {
	case string:
		return v, nil
	case map[string]any:
		if raw, present := v["name"]; present {
			name, ok := raw.(string)
			if !ok {
				return "", fmt.Errorf("name must be a string")
			}
			return name, nil
		}
		subdir := ""
		for _, key := range []string{"subdir", "platform"} {
			if raw, present := v[key]; present {
				s, ok := raw.(string)
				if !ok {
					return "", fmt.Errorf("%s must be a string", key)
				}
				subdir = s
				break
			}
		}
		if subdir == "" {
			return "", fmt.Errorf("a platform table needs a name or a subdir")
		}
		return derivedPlatformName(subdir, v)
	default:
		return "", fmt.Errorf("must be a string or a table")
	}
}

// platformVirtualPackageKeys are the virtual-package keys of a platform
// table, in the order pixi puts them in a derived platform name. osx is
// pixi's other spelling of macos.
var platformVirtualPackageKeys = []string{"cuda", "amdgpu", "archspec", "glibc", "linux", "macos", "windows"}

// derivedPlatformName returns the name pixi gives a platform table without
// a name key: the subdir, then "-<key>-<value>" for each virtual package,
// first the keys of platformVirtualPackageKeys in that order, then the
// "__" keys sorted, without their leading underscores. Values are written
// as conda prints the version (lower case, no leading zeros), and every run
// of characters other than letters and digits becomes one '-'. Two keys
// add a second part: cuda = { driver, arch } adds cuda-arch-<arch>, and
// amdgpu = "gfx90a" adds amdgpu-arch-9-0-10 (amdgpu = true adds only
// amdgpu-0).
//
// This is pixi's rule as 0.82.1 and 0.86.0 apply it, checked against both
// for the forms in the tests, with one difference: pixi also leaves out of
// the name a virtual package that equals the default pixi assumes for the
// subdir (glibc = "2.28" on linux-64, for example). Those defaults change
// between pixi releases, so this name keeps such a package; an archspec
// written with a version ("1=x86_64_v3") may be placed differently too.
// Following pixi exactly would mean carrying its version parser and its
// table of defaults. A manifest that needs a stable name sets name.
func derivedPlatformName(subdir string, table map[string]any) (string, error) {
	parts := []string{subdir}
	extra := map[string]string{} // "__" virtual packages, by name
	for _, key := range platformVirtualPackageKeys {
		raw, present := table[key]
		if !present && key == "macos" {
			raw, present = table["osx"]
		}
		if !present {
			continue
		}
		switch v := raw.(type) {
		case string:
			switch key {
			case "amdgpu":
				parts = append(parts, "amdgpu-0")
				extra["__amdgpu_arch"] = amdgpuISA(v)
			case "archspec":
				parts = append(parts, "archspec-"+nameSegment(v))
			default:
				parts = append(parts, key+"-"+nameSegment(versionText(v)))
			}
		case bool:
			if key != "amdgpu" {
				return "", fmt.Errorf("%s must be a string", key)
			}
			parts = append(parts, "amdgpu-0")
		case map[string]any:
			if key != "cuda" {
				return "", fmt.Errorf("%s must be a string", key)
			}
			driver, ok := v["driver"].(string)
			if !ok {
				return "", fmt.Errorf("cuda.driver must be a string")
			}
			parts = append(parts, "cuda-"+nameSegment(versionText(driver)))
			if a, present := v["arch"]; present {
				arch, ok := a.(string)
				if !ok {
					return "", fmt.Errorf("cuda.arch must be a string")
				}
				extra["__cuda_arch"] = arch
			}
		default:
			return "", fmt.Errorf("%s must be a string", key)
		}
	}
	for key, raw := range table {
		if !strings.HasPrefix(key, "__") {
			continue
		}
		v, ok := raw.(string)
		if !ok {
			return "", fmt.Errorf("%s must be a string", key)
		}
		extra[key] = v
	}
	names := make([]string, 0, len(extra))
	for name := range extra {
		names = append(names, name)
	}
	slices.Sort(names)
	for _, name := range names {
		value := extra[name]
		version, build, hasBuild := strings.Cut(value, "=")
		text := versionText(version)
		if hasBuild && build != "" && build != "0" {
			text += "=" + build
		}
		parts = append(parts, nameSegment(strings.TrimLeft(name, "_"))+"-"+nameSegment(text))
	}
	return strings.Join(parts, "-"), nil
}

// versionText returns a conda version as conda prints it: in lower case,
// without leading zeros in its numbers ("12.00" is "12.0").
func versionText(v string) string {
	v = strings.ToLower(v)
	var b strings.Builder
	for i := 0; i < len(v); {
		if !isDigit(v[i]) {
			b.WriteByte(v[i])
			i++
			continue
		}
		j := i
		for j < len(v) && isDigit(v[j]) {
			j++
		}
		run := strings.TrimLeft(v[i:j], "0")
		if run == "" {
			run = "0"
		}
		b.WriteString(run)
		i = j
	}
	return b.String()
}

// amdgpuISA returns the ISA version of an AMDGPU target name, as pixi
// derives __amdgpu_arch from it: gfx90a is 9.0.10 (the major version, then
// one hexadecimal digit each for the minor version and the stepping). A
// value that is not of that form is returned as written; pixi refuses it.
func amdgpuISA(target string) string {
	digits, ok := strings.CutPrefix(strings.ToLower(target), "gfx")
	if !ok || len(digits) < 3 {
		return target
	}
	major := digits[:len(digits)-2]
	minor, err1 := strconv.ParseUint(digits[len(digits)-2:len(digits)-1], 16, 8)
	stepping, err2 := strconv.ParseUint(digits[len(digits)-1:], 16, 8)
	if _, err := strconv.ParseUint(major, 10, 32); err != nil || err1 != nil || err2 != nil {
		return target
	}
	return fmt.Sprintf("%s.%d.%d", versionText(major), minor, stepping)
}

// nameSegment turns every run of characters other than ASCII letters and
// digits into one '-' and drops a leading or trailing '-', as pixi does for
// each part of a derived platform name.
func nameSegment(s string) string {
	var b strings.Builder
	dash := false
	for i := 0; i < len(s); i++ {
		c := s[i]
		if isDigit(c) || ('a' <= c && c <= 'z') || ('A' <= c && c <= 'Z') {
			b.WriteByte(c)
			dash = false
		} else if !dash {
			b.WriteByte('-')
			dash = true
		}
	}
	return strings.Trim(b.String(), "-")
}

func isDigit(c byte) bool { return '0' <= c && c <= '9' }
