package builtin

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"reasonix/internal/shownfile"
	"reasonix/internal/tool"
)

type showFile struct {
	workDir     string
	paths       *PathResolver
	forbidRoots []string
}

func init()                     { tool.RegisterBuiltin(showFile{}) }
func (showFile) Name() string   { return "show_file" }
func (showFile) ReadOnly() bool { return true }
func (showFile) Description() string {
	return "Share existing deliverables for download. files: [[name, path, format], ...]. Use show_image to display image content. 展示一个或多个已有文件供用户下载，格式为 [[文件名,文件路径,格式]]。展示图片内容请调用 show_image。"
}
func (showFile) Schema() json.RawMessage {
	return json.RawMessage(`{"type":"object","properties":{"files":{"type":"array","minItems":1,"maxItems":32,"items":{"type":"array","items":{"type":"string"},"minItems":3,"maxItems":3}}},"required":["files"]}`)
}

type shownEntry struct {
	ID       string `json:"id"`
	Name     string `json:"name"`
	Path     string `json:"path"`
	Format   string `json:"format"`
	Size     int64  `json:"size"`
	Modified int64  `json:"modified"`
}

func (s showFile) Execute(ctx context.Context, args json.RawMessage) (string, error) {
	var input struct {
		Files [][]string `json:"files"`
	}
	if json.Unmarshal(args, &input) != nil && json.Unmarshal(args, &input.Files) != nil || len(input.Files) < 1 || len(input.Files) > 32 {
		return "", fmt.Errorf("expected files: [[name, path, format], ...] (1-32 files)")
	}
	files := make([]shownEntry, 0, len(input.Files))
	for i, row := range input.Files {
		if err := ctx.Err(); err != nil {
			return "", err
		}
		if len(row) != 3 || strings.TrimSpace(row[1]) == "" {
			return "", fmt.Errorf("files[%d]: expected [name, path, format]", i)
		}
		name, format := strings.TrimSpace(row[0]), strings.TrimSpace(row[2])
		rp := resolveReadablePath(s.workDir, row[1], s.paths)
		path, err := filepath.Abs(rp.Path)
		if err != nil || confineRead(s.forbidRoots, path) {
			return "", fmt.Errorf("files[%d]: file unavailable", i)
		}
		path, err = filepath.EvalSymlinks(path)
		if err != nil || confineRead(s.forbidRoots, path) {
			return "", fmt.Errorf("files[%d]: file unavailable", i)
		}
		info, err := os.Stat(path)
		if err != nil || !info.Mode().IsRegular() {
			return "", fmt.Errorf("files[%d]: expected a regular file", i)
		}
		if name == "" {
			name = filepath.Base(path)
		}
		if strings.ContainsAny(name, "/\\\r\n\x00") || len(name) > 512 || len(format) > 100 {
			return "", fmt.Errorf("files[%d]: invalid name or format", i)
		}
		if format == "" {
			format = strings.TrimPrefix(filepath.Ext(path), ".")
		}
		files = append(files, shownEntry{Name: name, Path: path, Format: format, Size: info.Size(), Modified: info.ModTime().UnixMilli()})
	}
	for i := range files {
		info, err := os.Lstat(files[i].Path)
		if err != nil || !info.Mode().IsRegular() || info.Size() != files[i].Size || info.ModTime().UnixMilli() != files[i].Modified {
			return "", fmt.Errorf("files[%d]: file changed", i)
		}
		files[i].ID, err = shownfile.Publish(files[i].Path, info)
		if err != nil {
			return "", fmt.Errorf("share file: %w", err)
		}
	}
	data, err := json.Marshal(map[string]any{"kind": "show_file", "files": files})
	return string(data), err
}
