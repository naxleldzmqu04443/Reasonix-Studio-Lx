package skill

import (
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"strconv"
	"strings"
	"unicode/utf8"
)

func resourcePath(name string) bool {
	if !fs.ValidPath(name) || strings.ContainsAny(name, "\\:\r\n") {
		return false
	}
	for part := range strings.SplitSeq(name, "/") {
		if strings.HasPrefix(part, ".") || part == "node_modules" || part == "__pycache__" {
			return false
		}
	}
	return true
}

// Resource names belong to the invocation, not the cache-stable skill list.
func resourceIndex(sk Skill) string {
	if filepath.Base(sk.Path) != SkillFile {
		return ""
	}
	dir := filepath.Dir(sk.Path)
	var lines strings.Builder
	left := 1024
	for _, folder := range []string{"references", "scripts", "assets"} {
		if left <= 0 {
			break
		}
		fs.WalkDir(os.DirFS(dir), folder, func(name string, e fs.DirEntry, err error) error {
			if err != nil {
				return nil
			}
			if left <= 0 || lines.Len()+len(name) > 16384 {
				left = 0
				return fs.SkipAll
			}
			left--
			if !resourcePath(name) || e.Type()&os.ModeSymlink != 0 || strings.Count(name, "/") > 12 {
				if e.IsDir() {
					return fs.SkipDir
				}
				return nil
			}
			if e.IsDir() || !e.Type().IsRegular() {
				return nil
			}
			if folder == "scripts" && (!isScriptExt(path.Ext(name)) || path.Dir(name) == folder) {
				return nil
			}
			fmt.Fprintf(&lines, "- %s\n", strconv.Quote(name))
			return nil
		})
	}
	if lines.Len() == 0 && left > 0 {
		return ""
	}
	if left <= 0 {
		lines.WriteString("(Index limited. Inspect the relevant directory for more files.)\n")
	}
	return fmt.Sprintf("\n\n## Skill resources\nRoot: %s\nUse read_skill with name=%q and resource=<relative path> to load relevant Markdown under references/ only when needed. For other files or if unavailable, use file tools relative to the root above.\n%s", strconv.Quote(dir), sk.Name, lines.String())
}

func readReference(sk Skill, name string) (string, error) {
	if filepath.Base(sk.Path) != SkillFile || !strings.HasPrefix(name, "references/") || !resourcePath(name) || !strings.EqualFold(path.Ext(name), ".md") {
		return "", errors.New("read_skill requires a relative references/...md path")
	}
	root, err := os.OpenRoot(filepath.Dir(sk.Path))
	if err != nil {
		return "", err
	}
	defer root.Close()
	rel, err := filepath.Localize(name)
	if err != nil {
		return "", err
	}
	for part := rel; part != "."; part = filepath.Dir(part) {
		info, err := root.Lstat(part)
		if err != nil {
			return "", err
		}
		if info.Mode()&os.ModeSymlink != 0 || (part == rel && !info.Mode().IsRegular()) {
			return "", errors.New("invalid skill reference")
		}
	}
	f, err := root.Open(rel)
	if err != nil {
		return "", err
	}
	defer f.Close()
	const limit = 256 << 10
	data, err := io.ReadAll(io.LimitReader(f, limit+1))
	if err != nil {
		return "", err
	}
	if len(data) > limit {
		return "", errors.New("reference exceeds 256 KiB, read a range with read_file")
	}
	if !utf8.Valid(data) {
		return "", errors.New("skill reference must be UTF-8")
	}
	return string(data), nil
}

// Subagent runners receive the body directly, bypassing Render.
func (s *Store) prepareInvocation(sk Skill) Skill {
	sk = s.Prepare(sk)
	if sk.RunAs == RunSubagent {
		sk.Body = resourceIndex(sk) + sk.Body
	}
	return sk
}
