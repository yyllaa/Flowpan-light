package plugins

import (
	"fmt"
	"net/url"
	"path"
	"strings"
)

// NormalizeSource turns the accepted GitHub URL forms into one canonical
// source identity and index URL. The default GitHub layout is
// <repo>/plugins/index.json, which lets Flowpan host its own marketplace in a
// subdirectory without requiring another repository.
func NormalizeSource(input SourceInput) (SourceSpec, error) {
	raw := strings.TrimSpace(input.URL)
	if raw == BuiltinSourceURL {
		return SourceSpec{
			Kind:          SourceKindBuiltin,
			URL:           BuiltinSourceURL,
			NormalizedURL: BuiltinSourceURL,
			IndexURL:      BuiltinSourceURL,
		}, nil
	}
	parsed, err := url.Parse(raw)
	if err != nil || parsed == nil || parsed.Scheme != "https" || parsed.Host == "" || parsed.User != nil || parsed.RawQuery != "" || parsed.Fragment != "" {
		return SourceSpec{}, fmt.Errorf("插件源必须是没有查询参数的 HTTPS GitHub 地址")
	}
	switch strings.ToLower(parsed.Hostname()) {
	case "github.com", "www.github.com":
		return normalizeGitHubRepositorySource(parsed, input)
	case "raw.githubusercontent.com":
		return normalizeGitHubRawIndexSource(parsed, input)
	default:
		return SourceSpec{}, fmt.Errorf("仅支持 GitHub 插件源")
	}
}

func normalizeGitHubRepositorySource(parsed *url.URL, input SourceInput) (SourceSpec, error) {
	segments := splitURLPath(parsed.Path)
	if len(segments) < 2 {
		return SourceSpec{}, fmt.Errorf("GitHub 地址必须包含 owner 和 repository")
	}
	owner := segments[0]
	repository := strings.TrimSuffix(segments[1], ".git")
	if !validGitHubSegment(owner) || !validGitHubSegment(repository) {
		return SourceSpec{}, fmt.Errorf("GitHub owner 或 repository 无效")
	}
	branch := strings.TrimSpace(input.Branch)
	indexPath := strings.Trim(strings.TrimSpace(input.IndexPath), "/")
	if len(segments) > 2 {
		switch segments[2] {
		case "tree", "blob":
			if len(segments) < 4 || !validGitHubBranch(segments[3]) {
				return SourceSpec{}, fmt.Errorf("GitHub 地址缺少有效分支")
			}
			if branch != "" && branch != segments[3] {
				return SourceSpec{}, fmt.Errorf("插件源分支与地址不一致")
			}
			branch = segments[3]
			if len(segments) > 4 {
				addressPath := strings.Join(segments[4:], "/")
				if segments[2] == "blob" {
					if indexPath != "" && indexPath != addressPath {
						return SourceSpec{}, fmt.Errorf("插件源索引路径与地址不一致")
					}
					indexPath = addressPath
				} else {
					if indexPath != "" && indexPath != addressPath {
						return SourceSpec{}, fmt.Errorf("插件源目录与地址不一致")
					}
					indexPath = addressPath
				}
			}
		default:
			return SourceSpec{}, fmt.Errorf("GitHub 插件源只支持 repository、tree 或 blob 地址")
		}
	}
	if branch == "" {
		branch = "main"
	}
	if !validGitHubBranch(branch) {
		return SourceSpec{}, fmt.Errorf("插件源分支无效")
	}
	if indexPath == "" {
		indexPath = "plugins/index.json"
	} else if !strings.HasSuffix(indexPath, ".json") {
		indexPath += "/index.json"
	}
	if !validIndexPath(indexPath) {
		return SourceSpec{}, fmt.Errorf("插件源索引路径无效")
	}
	ownerKey := strings.ToLower(owner)
	repositoryKey := strings.ToLower(repository)
	return SourceSpec{
		Kind:          SourceKindGitHub,
		URL:           "https://github.com/" + owner + "/" + repository,
		NormalizedURL: "github://" + ownerKey + "/" + repositoryKey + "?branch=" + branch + "&index=" + indexPath,
		IndexURL:      "https://raw.githubusercontent.com/" + owner + "/" + repository + "/" + branch + "/" + indexPath,
		Branch:        branch,
	}, nil
}

func normalizeGitHubRawIndexSource(parsed *url.URL, input SourceInput) (SourceSpec, error) {
	if strings.TrimSpace(input.Branch) != "" || strings.TrimSpace(input.IndexPath) != "" {
		return SourceSpec{}, fmt.Errorf("raw GitHub 索引地址不能额外指定分支或路径")
	}
	segments := splitURLPath(parsed.Path)
	if len(segments) < 4 {
		return SourceSpec{}, fmt.Errorf("raw GitHub 地址必须包含 owner、repository、branch 和索引文件")
	}
	owner, repository, branch := segments[0], segments[1], segments[2]
	indexPath := strings.Join(segments[3:], "/")
	if !validGitHubSegment(owner) || !validGitHubSegment(repository) || !validGitHubBranch(branch) || !validIndexPath(indexPath) {
		return SourceSpec{}, fmt.Errorf("raw GitHub 插件源无效")
	}
	return SourceSpec{
		Kind:          SourceKindIndex,
		URL:           parsed.String(),
		NormalizedURL: "github://" + strings.ToLower(owner) + "/" + strings.ToLower(repository) + "?branch=" + branch + "&index=" + indexPath,
		IndexURL:      parsed.String(),
		Branch:        branch,
	}, nil
}

func splitURLPath(value string) []string {
	parts := strings.Split(strings.Trim(value, "/"), "/")
	result := make([]string, 0, len(parts))
	for _, part := range parts {
		part = strings.TrimSpace(part)
		if part != "" {
			result = append(result, part)
		}
	}
	return result
}

func validGitHubSegment(value string) bool {
	if value == "" || len(value) > 100 {
		return false
	}
	for _, r := range value {
		if r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || r == '-' || r == '_' || r == '.' {
			continue
		}
		return false
	}
	return !strings.HasPrefix(value, ".") && !strings.HasSuffix(value, ".")
}

func validGitHubBranch(value string) bool {
	if value == "" || len(value) > 120 || strings.Contains(value, "..") || strings.ContainsAny(value, "\\~^:?*[\t\n\r ") {
		return false
	}
	return true
}

func validIndexPath(value string) bool {
	if value == "" || len(value) > 240 || strings.Contains(value, "\\") || !strings.HasSuffix(value, ".json") {
		return false
	}
	clean := path.Clean(value)
	return clean == value && clean != "." && !strings.HasPrefix(clean, "../") && !strings.HasPrefix(clean, "/")
}
