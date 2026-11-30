package reclaim

import (
	"errors"
	"path"
	"strings"
)

var errEmptyDatasetPath = errors.New("dataset storage path is empty")

// datasetStoragePath 校验资源记录的地址，空地址不代表共享存储根目录。
// 工作负载的空 subPath 仍由 StoragePath 按真实的整卷挂载处理。
func datasetStoragePath(raw string) (string, error) {
	relative, err := DownloadPath(strings.TrimSpace(raw))
	if err != nil {
		return "", err
	}
	if relative == "" {
		return "", errEmptyDatasetPath
	}
	return relative, nil
}

// StoragePath returns a path relative to a shared filesystem, independent of the host OS.
func StoragePath(raw string) (string, error) {
	raw = strings.Trim(strings.ReplaceAll(raw, "\\", "/"), "/")
	for _, part := range strings.Split(raw, "/") {
		if part == ".." || strings.ContainsAny(part, "\x00:") {
			return "", errors.New("invalid shared storage path")
		}
	}
	cleaned := path.Clean(raw)
	if cleaned == "." {
		return "", nil
	}
	return cleaned, nil
}

func overlaps(first, second string) bool {
	return first == "" || second == "" || first == second ||
		strings.HasPrefix(first, second+"/") || strings.HasPrefix(second, first+"/")
}

func segments(relative string) []string {
	if relative == "" {
		return nil
	}
	return strings.Split(relative, "/")
}

type pathIndex struct {
	covered  bool
	children map[string]*pathIndex
}

func (index *pathIndex) add(relative string) {
	node := index
	for _, part := range segments(relative) {
		if node.covered {
			return
		}
		if node.children == nil {
			node.children = make(map[string]*pathIndex)
		}
		if node.children[part] == nil {
			node.children[part] = &pathIndex{}
		}
		node = node.children[part]
	}
	node.covered = true
	node.children = nil
}

func (index *pathIndex) overlaps(relative string) bool {
	node := index
	for _, part := range segments(relative) {
		if node.covered {
			return true
		}
		node = node.children[part]
		if node == nil {
			return false
		}
	}
	return node.covered || len(node.children) != 0
}

func (index *pathIndex) below(part string) *pathIndex {
	if index == nil || index.covered {
		return index
	}
	return index.children[part]
}

// roots lists the minimal set of covered directories.
func (index *pathIndex) roots(prefix string) []string {
	if index.covered {
		return []string{prefix}
	}
	var roots []string
	for name, child := range index.children {
		roots = append(roots, child.roots(path.Join(prefix, name))...)
	}
	return roots
}
