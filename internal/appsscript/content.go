package appsscript

import (
	"cmp"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"net/url"
	"slices"
	"strings"

	scriptapi "google.golang.org/api/script/v1"
)

func editorURL(scriptID string) string {
	if scriptID == "" {
		return ""
	}
	return "https://script.google.com/d/" + url.PathEscape(scriptID) + "/edit"
}

func sha256Hex(source string) string {
	sum := sha256.Sum256([]byte(source))
	return hex.EncodeToString(sum[:])
}

func canonicalJSON(raw string) (string, error) {
	dec := json.NewDecoder(strings.NewReader(raw))
	dec.UseNumber()
	var value any
	if err := dec.Decode(&value); err != nil {
		return "", err
	}
	var extra any
	if err := dec.Decode(&extra); !errors.Is(err, io.EOF) {
		if err == nil {
			return "", fmt.Errorf("manifest must be a single JSON value")
		}
		return "", fmt.Errorf("manifest must be a single JSON value: %w", err)
	}
	body, err := json.Marshal(value)
	if err != nil {
		return "", err
	}
	return string(body), nil
}

func isManifestFile(file *scriptapi.File) bool {
	if file == nil {
		return false
	}
	return file.Type == fileTypeJSON || file.Name == fileNameManifest
}

type normalizedFile struct {
	Name   string
	Type   string
	Source string
}

func normalizeFiles(files []*scriptapi.File) ([]normalizedFile, error) {
	out := make([]normalizedFile, 0, len(files))
	seen := make(map[string]struct{}, len(files))
	for _, file := range files {
		if file == nil {
			return nil, fmt.Errorf("script file list contains a nil file")
		}
		name := strings.TrimSpace(file.Name)
		if name == "" {
			return nil, fmt.Errorf("script file is missing a name")
		}
		if _, ok := seen[name]; ok {
			return nil, fmt.Errorf("duplicate script file %q", name)
		}
		seen[name] = struct{}{}
		source := file.Source
		if isManifestFile(file) {
			canon, err := canonicalJSON(source)
			if err != nil {
				return nil, fmt.Errorf("file %s is not valid JSON: %w", name, err)
			}
			source = canon
		}
		out = append(out, normalizedFile{Name: name, Type: file.Type, Source: source})
	}
	slices.SortFunc(out, func(a, b normalizedFile) int { return cmp.Compare(a.Name, b.Name) })
	return out, nil
}

func filesMatch(desired, actual []*scriptapi.File) (bool, error) {
	left, err := normalizeFiles(desired)
	if err != nil {
		return false, err
	}
	right, err := normalizeFiles(actual)
	if err != nil {
		return false, fmt.Errorf("readback: %w", err)
	}
	return slices.Equal(left, right), nil
}

func fileInventory(files []*scriptapi.File, includeSource bool) []toolFile {
	out := make([]toolFile, 0, len(files))
	for _, file := range files {
		if file == nil {
			continue
		}
		item := toolFile{
			Name:   file.Name,
			Type:   file.Type,
			SHA256: sha256Hex(file.Source),
			Bytes:  len(file.Source),
		}
		if includeSource {
			source := file.Source
			item.Source = &source
		}
		out = append(out, item)
	}
	slices.SortFunc(out, func(a, b toolFile) int { return cmp.Compare(a.Name, b.Name) })
	return out
}

func changedFiles(before, after []*scriptapi.File) ([]toolChange, error) {
	left, err := indexFiles(before)
	if err != nil {
		return nil, err
	}
	right, err := indexFiles(after)
	if err != nil {
		return nil, err
	}
	names := map[string]struct{}{}
	for name := range left {
		names[name] = struct{}{}
	}
	for name := range right {
		names[name] = struct{}{}
	}
	var changes []toolChange
	for _, name := range slices.Sorted(maps.Keys(names)) {
		bf, bok := left[name]
		af, aok := right[name]
		switch {
		case bok && aok && bf.Type == af.Type && bf.Source == af.Source:
			continue
		case bok && aok:
			changes = append(changes, toolChange{
				Name:         name,
				Type:         af.Type,
				SHA256Before: sha256Hex(bf.Raw),
				SHA256After:  sha256Hex(af.Raw),
			})
		case bok:
			changes = append(changes, toolChange{Name: name, Type: bf.Type, SHA256Before: sha256Hex(bf.Raw)})
		default:
			changes = append(changes, toolChange{Name: name, Type: af.Type, SHA256After: sha256Hex(af.Raw)})
		}
	}
	return changes, nil
}

type indexedFile struct {
	Type   string
	Source string
	Raw    string
}

func indexFiles(files []*scriptapi.File) (map[string]indexedFile, error) {
	normalized, err := normalizeFiles(files)
	if err != nil {
		return nil, err
	}
	raw := make(map[string]string, len(files))
	types := make(map[string]string, len(files))
	for _, file := range files {
		if file == nil {
			continue
		}
		raw[file.Name] = file.Source
		types[file.Name] = file.Type
	}
	out := make(map[string]indexedFile, len(normalized))
	for _, file := range normalized {
		out[file.Name] = indexedFile{Type: file.Type, Source: file.Source, Raw: raw[file.Name]}
		if file.Type == "" {
			out[file.Name] = indexedFile{Type: types[file.Name], Source: file.Source, Raw: raw[file.Name]}
		}
	}
	return out, nil
}

func projectHasCode(content *scriptapi.Content) bool {
	if content == nil {
		return false
	}
	for _, file := range content.Files {
		if file == nil || isManifestFile(file) {
			continue
		}
		if strings.TrimSpace(file.Source) != "" {
			return true
		}
	}
	return false
}

func mismatchDetail(desired, actual []*scriptapi.File) string {
	changes, err := changedFiles(actual, desired)
	if err != nil {
		return err.Error()
	}
	if len(changes) == 0 {
		return "readback did not match the uploaded files"
	}
	parts := make([]string, 0, len(changes))
	for _, change := range changes {
		switch {
		case change.SHA256Before != "" && change.SHA256After != "":
			parts = append(parts, fmt.Sprintf("%s sha256: expected %s, got %s", change.Name, change.SHA256After, change.SHA256Before))
		case change.SHA256After != "":
			parts = append(parts, fmt.Sprintf("missing readback file %s sha256 %s", change.Name, change.SHA256After))
		default:
			parts = append(parts, fmt.Sprintf("unexpected readback file %s sha256 %s", change.Name, change.SHA256Before))
		}
	}
	return "readback mismatch: " + strings.Join(parts, "; ")
}
