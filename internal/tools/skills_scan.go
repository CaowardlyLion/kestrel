package tools

import (
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/ericcao/kestrel/internal/memory"
)

const maxSkillScanDepth = 5

// ScannedSkill represents a read-only external skill discovered on disk with secrets redacted.
type ScannedSkill struct {
	Source      string `json:"source"`
	Name        string `json:"name"`
	Description string `json:"description"`
	Body        string `json:"body"`
	Path        string `json:"path"`
}

type skillRoot struct {
	source string
	relDir string
}

var externalSkillRoots = []skillRoot{
	{source: "claude", relDir: filepath.Join(".claude", "skills")},
	{source: "codex", relDir: filepath.Join(".codex", "skills")},
	{source: "agents", relDir: filepath.Join(".agents", "skills")},
}

// ScanExternalSkills scans <homeDir>/.claude/skills, <homeDir>/.codex/skills,
// and <homeDir>/.agents/skills for SKILL.md files (max depth 5, refusing symlinks),
// parses YAML frontmatter name & description + body, redacts secrets, and returns
// the list without modifying any source files.
func ScanExternalSkills(homeDir string) ([]ScannedSkill, error) {
	if strings.TrimSpace(homeDir) == "" {
		var err error
		homeDir, err = os.UserHomeDir()
		if err != nil {
			return nil, fmt.Errorf("resolve home directory: %w", err)
		}
	}

	var skills []ScannedSkill
	for _, root := range externalSkillRoots {
		rootPath := filepath.Join(homeDir, root.relDir)
		info, err := os.Lstat(rootPath)
		if err != nil {
			if os.IsNotExist(err) {
				continue
			}
			return nil, fmt.Errorf("stat %s: %w", rootPath, err)
		}
		if info.Mode()&os.ModeSymlink != 0 || !info.IsDir() {
			continue
		}

		err = filepath.WalkDir(rootPath, func(path string, d fs.DirEntry, walkErr error) error {
			if walkErr != nil {
				return walkErr
			}
			if d.Type()&os.ModeSymlink != 0 {
				if d.IsDir() {
					return filepath.SkipDir
				}
				return nil
			}

			rel, err := filepath.Rel(rootPath, path)
			if err != nil {
				return err
			}
			depth := 0
			if rel != "." {
				depth = strings.Count(filepath.ToSlash(rel), "/") + 1
			}
			if d.IsDir() {
				if depth >= maxSkillScanDepth {
					return filepath.SkipDir
				}
				return nil
			}
			if depth > maxSkillScanDepth || d.Name() != "SKILL.md" {
				return nil
			}

			raw, err := os.ReadFile(path)
			if err != nil {
				return fmt.Errorf("read %s: %w", path, err)
			}
			name, desc, body := parseSkillMarkdown(string(raw), filepath.Base(filepath.Dir(path)))

			redactedName, _ := memory.RedactSecrets(name)
			redactedDesc, _ := memory.RedactSecrets(desc)
			redactedBody, _ := memory.RedactSecrets(body)

			skills = append(skills, ScannedSkill{
				Source:      root.source,
				Name:        redactedName,
				Description: redactedDesc,
				Body:        redactedBody,
				Path:        path,
			})
			return nil
		})
		if err != nil {
			return nil, fmt.Errorf("scan %s: %w", rootPath, err)
		}
	}

	sort.Slice(skills, func(i, j int) bool {
		if skills[i].Source != skills[j].Source {
			return skills[i].Source < skills[j].Source
		}
		return skills[i].Path < skills[j].Path
	})
	return skills, nil
}

func parseSkillMarkdown(content, fallbackName string) (name, description, body string) {
	normalized := strings.ReplaceAll(content, "\r\n", "\n")
	lines := strings.Split(normalized, "\n")

	if len(lines) > 0 && strings.TrimSpace(lines[0]) == "---" {
		endIdx := -1
		for i := 1; i < len(lines); i++ {
			if strings.TrimSpace(lines[i]) == "---" {
				endIdx = i
				break
			}
		}
		if endIdx != -1 {
			for _, line := range lines[1:endIdx] {
				trimmed := strings.TrimSpace(line)
				if trimmed == "" || strings.HasPrefix(trimmed, "#") {
					continue
				}
				k, v, ok := strings.Cut(trimmed, ":")
				if !ok {
					continue
				}
				key := strings.ToLower(strings.TrimSpace(k))
				val := unquoteYAMLValue(strings.TrimSpace(v))
				switch key {
				case "name":
					name = val
				case "description":
					description = val
				}
			}
			body = strings.TrimSpace(strings.Join(lines[endIdx+1:], "\n"))
		} else {
			body = strings.TrimSpace(normalized)
		}
	} else {
		body = strings.TrimSpace(normalized)
	}

	if name == "" {
		name = fallbackName
	}
	return name, description, body
}

func unquoteYAMLValue(v string) string {
	if len(v) >= 2 {
		if (v[0] == '"' && v[len(v)-1] == '"') || (v[0] == '\'' && v[len(v)-1] == '\'') {
			return v[1 : len(v)-1]
		}
	}
	return v
}
