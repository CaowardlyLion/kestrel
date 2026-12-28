package tools

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestScanExternalSkills(t *testing.T) {
	home := t.TempDir()

	// 1. Valid skill in .claude/skills with secret in body
	claudeSkillDir := filepath.Join(home, ".claude", "skills", "deploy-helper")
	if err := os.MkdirAll(claudeSkillDir, 0o755); err != nil {
		t.Fatal(err)
	}
	claudeContent := "---\nname: \"deploy-helper\"\ndescription: 'Automate deployments'\n---\n\nUse key sk-proj-1234567890abcdefghij1234567890abcdefghij when testing.\n"
	claudePath := filepath.Join(claudeSkillDir, "SKILL.md")
	if err := os.WriteFile(claudePath, []byte(claudeContent), 0o644); err != nil {
		t.Fatal(err)
	}

	// 2. Valid skill in .agents/skills without frontmatter name (falls back to dir name)
	agentsSkillDir := filepath.Join(home, ".agents", "skills", "lint-check")
	if err := os.MkdirAll(agentsSkillDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(agentsSkillDir, "SKILL.md"), []byte("# Lint\nRun go vet."), 0o644); err != nil {
		t.Fatal(err)
	}

	// 3. Too deep skill (> depth 5) in .codex/skills/a/b/c/d/e/SKILL.md (depth 6)
	tooDeepDir := filepath.Join(home, ".codex", "skills", "a", "b", "c", "d", "e")
	if err := os.MkdirAll(tooDeepDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(tooDeepDir, "SKILL.md"), []byte("---\nname: too-deep\n---\nbody"), 0o644); err != nil {
		t.Fatal(err)
	}

	// 4. Symlinked skill file and symlinked dir must be refused
	outsideFile := filepath.Join(home, "outside.md")
	if err := os.WriteFile(outsideFile, []byte("---\nname: secret-link\n---\nbody"), 0o644); err != nil {
		t.Fatal(err)
	}
	symSkillDir := filepath.Join(home, ".codex", "skills", "sym-skill")
	if err := os.MkdirAll(symSkillDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outsideFile, filepath.Join(symSkillDir, "SKILL.md")); err != nil {
		t.Fatal(err)
	}

	skills, err := ScanExternalSkills(home)
	if err != nil {
		t.Fatalf("ScanExternalSkills: %v", err)
	}
	if len(skills) != 2 {
		t.Fatalf("expected 2 skills, got %d: %+v", len(skills), skills)
	}

	// Sorted by source: agents, claude
	if skills[0].Source != "agents" || skills[0].Name != "lint-check" || !strings.Contains(skills[0].Body, "Run go vet.") {
		t.Fatalf("unexpected first skill: %+v", skills[0])
	}
	if skills[1].Source != "claude" || skills[1].Name != "deploy-helper" || skills[1].Description != "Automate deployments" {
		t.Fatalf("unexpected second skill: %+v", skills[1])
	}
	if !strings.Contains(skills[1].Body, "[REDACTED:openai_api_key]") || strings.Contains(skills[1].Body, "sk-proj-") {
		t.Fatalf("expected secret redacted in body, got %q", skills[1].Body)
	}

	// Verify source file on disk was NOT modified
	rawOnDisk, err := os.ReadFile(claudePath)
	if err != nil {
		t.Fatal(err)
	}
	if string(rawOnDisk) != claudeContent {
		t.Fatal("source SKILL.md was modified on disk")
	}
}
