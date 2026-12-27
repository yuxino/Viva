package library

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"path"
	"regexp"
	"sort"
	"strings"
	"unicode"
	"unicode/utf8"
)

type Match struct {
	Path         string
	Line, Column int // one-based Unicode code point coordinates
	Text         string
}

const (
	maxSearchBytes = 32 << 20
	maxResults     = 100
	maxQuery       = 256
)

func (l *Library) walk(ctx context.Context, visit func(*os.Root, string, bool) error) error {
	dir, err := l.directory(".")
	if err != nil {
		return err
	}
	defer dir.Close()
	budget := maxEntries
	var scan func(*os.Root, string, int) error
	scan = func(at *os.Root, prefix string, depth int) error {
		if err := ctx.Err(); err != nil {
			return err
		}
		if depth >= maxDepth {
			return ErrWorkspaceLimit
		}
		items, err := boundedEntries(at, budget)
		if err != nil {
			return err
		}
		budget -= len(items)
		sort.Slice(items, func(i, j int) bool { return items[i].Name() < items[j].Name() })
		for _, e := range items {
			if err := ctx.Err(); err != nil {
				return err
			}
			name := e.Name()
			if !validPath(name) {
				continue
			}
			rel := prefix + name
			if e.IsDir() {
				child, err := openChild(at, name, false)
				if errors.Is(err, fs.ErrNotExist) {
					continue
				}
				if err != nil {
					return err
				}
				if err = visit(at, rel, true); err == nil {
					err = scan(child, rel+"/", depth+1)
				}
				child.Close()
				if err != nil {
					return err
				}
			} else if e.Type().IsRegular() && documentPath(rel) {
				if err = visit(at, rel, false); err != nil {
					return err
				}
			}
		}
		return nil
	}
	return scan(dir, "", 0)
}

// Scan returns files and folders from the same traversal.
func (l *Library) Scan() (files, folders []string, err error) {
	err = l.walk(context.Background(), func(_ *os.Root, name string, isDir bool) error {
		if isDir {
			folders = append(folders, name)
		} else {
			files = append(files, name)
		}
		return nil
	})
	return files, folders, err
}

func (l *Library) List() ([]string, error)    { files, _, err := l.Scan(); return files, err }
func (l *Library) Folders() ([]string, error) { _, folders, err := l.Scan(); return folders, err }

// Search handles literal terms, never regular-expression source. Return at most
// 100 matches. ErrWorkspaceLimit distinguishes partial scans from no results.
func (l *Library) Search(ctx context.Context, query string) ([]Match, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if query == "" {
		return nil, nil
	}
	if !validText(query) || utf8.RuneCountInString(query) > maxQuery {
		return nil, errors.New("invalid search term")
	}
	find := func(s string) (int, int) {
		i := strings.Index(s, query)
		return i, i + len(query)
	}
	for _, r := range query {
		if unicode.SimpleFold(r) != r {
			re, err := regexp.Compile("(?i)" + regexp.QuoteMeta(query))
			if err != nil {
				return nil, err
			}
			find = func(s string) (int, int) {
				span := re.FindStringIndex(s)
				if span == nil {
					return -1, -1
				}
				return span[0], span[1]
			}
			break
		}
	}
	var results []Match
	remaining := int64(maxSearchBytes)
	var incomplete bool
	err := l.walk(ctx, func(dir *os.Root, rel string, isDir bool) error {
		if isDir {
			return nil
		}
		if remaining <= 0 {
			return ErrWorkspaceLimit
		}
		raw, _, err := readFile(dir, path.Base(rel), min(MaxDocumentBytes, remaining))
		if err != nil {
			if !errors.Is(err, fs.ErrNotExist) {
				incomplete = true
			}
			return nil
		}
		remaining -= int64(len(raw))
		if !validText(raw) {
			return nil
		}
		lineNumber := 0
		for line := range strings.SplitSeq(normalize(strings.TrimPrefix(raw, bom)), "\n") {
			if err := ctx.Err(); err != nil {
				return err
			}
			lineNumber++
			column := 1
			for offset := 0; offset < len(line); {
				start, end := find(line[offset:])
				if start < 0 {
					break
				}
				start, end = start+offset, end+offset
				column += utf8.RuneCountInString(line[offset:start])
				if len(results) == maxResults {
					return ErrWorkspaceLimit
				}
				results = append(results, Match{rel, lineNumber, column, excerpt(line, start, end)})
				column += utf8.RuneCountInString(line[start:end])
				offset = end
			}
		}
		return nil
	})
	if err == nil && incomplete {
		err = ErrWorkspaceLimit
	}
	return results, err
}

func excerpt(line string, start, end int) string {
	for n := 0; n < 72 && start > 0; n++ {
		_, size := utf8.DecodeLastRuneInString(line[:start])
		start -= size
	}
	for n := 0; n < 72 && end < len(line); n++ {
		_, size := utf8.DecodeRuneInString(line[end:])
		end += size
	}
	return strings.Clone(line[start:end])
}
