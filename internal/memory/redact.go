package memory

import (
	"regexp"
	"strings"
)

type secretRule struct {
	name string
	re   *regexp.Regexp
}

var secretRules = []secretRule{
	{
		name: "pem_private_key",
		re:   regexp.MustCompile(`-----BEGIN (?:[A-Z0-9 ]+ )?PRIVATE KEY-----[\s\S]*?-----END (?:[A-Z0-9 ]+ )?PRIVATE KEY-----`),
	},
	{
		name: "aws_access_key",
		re:   regexp.MustCompile(`\b(?:AKIA|ASIA|ABIA|ACCA)[0-9A-Z]{16}\b`),
	},
	{
		name: "aws_secret_key",
		re:   regexp.MustCompile(`(?i)\baws_secret_access_key\s*[:=]\s*['"]?[A-Za-z0-9/+=]{40}['"]?`),
	},
	{
		name: "anthropic_api_key",
		re:   regexp.MustCompile(`\bsk-ant-[A-Za-z0-9_-]{20,}\b`),
	},
	{
		name: "stripe_key",
		re:   regexp.MustCompile(`\b(?:sk|rk)_(?:live|test)_[A-Za-z0-9]{16,}\b`),
	},
	{
		name: "openai_api_key",
		re:   regexp.MustCompile(`\bsk-(?:proj-)?[A-Za-z0-9_-]{20,}\b`),
	},
	{
		name: "github_token",
		re:   regexp.MustCompile(`\b(?:(?:ghp|gho|ghu|ghs|ghr)_[A-Za-z0-9]{20,}|github_pat_[A-Za-z0-9_]{20,})\b`),
	},
	{
		name: "gitlab_token",
		re:   regexp.MustCompile(`\bglpat-[A-Za-z0-9_-]{20,}\b`),
	},
	{
		name: "slack_token",
		re:   regexp.MustCompile(`\bxox[baprs]-[A-Za-z0-9-]{10,}\b`),
	},
	{
		name: "slack_webhook",
		re:   regexp.MustCompile(`https://hooks\.slack\.com/services/T[A-Za-z0-9_]+/B[A-Za-z0-9_]+/[A-Za-z0-9_]+`),
	},
	{
		name: "google_api_key",
		re:   regexp.MustCompile(`\bAIza[0-9A-Za-z_-]{35}\b`),
	},
	{
		name: "huggingface_token",
		re:   regexp.MustCompile(`\bhf_[A-Za-z0-9]{20,}\b`),
	},
	{
		name: "npm_token",
		re:   regexp.MustCompile(`\bnpm_[A-Za-z0-9]{20,}\b`),
	},
	{
		name: "pypi_token",
		re:   regexp.MustCompile(`\bpypi-[A-Za-z0-9_-]{20,}\b`),
	},
	{
		name: "sendgrid_key",
		re:   regexp.MustCompile(`\bSG\.[A-Za-z0-9_-]{16,}\.[A-Za-z0-9_-]{16,}\b`),
	},
	{
		name: "twilio_key",
		re:   regexp.MustCompile(`\bSK[0-9a-fA-F]{32}\b`),
	},
	{
		name: "discord_webhook",
		re:   regexp.MustCompile(`https://(?:ptb\.|canary\.)?discord(?:app)?\.com/api/webhooks/[0-9]+/[A-Za-z0-9_-]+`),
	},
	{
		name: "jwt",
		re:   regexp.MustCompile(`\beyJ[A-Za-z0-9_-]{10,}\.eyJ[A-Za-z0-9_-]{10,}\.[A-Za-z0-9_-]{10,}\b`),
	},
	{
		name: "bearer_token",
		re:   regexp.MustCompile(`(?i)\bBearer\s+[A-Za-z0-9._~+/=-]{16,}`),
	},
	{
		name: "basic_auth_url",
		re:   regexp.MustCompile(`[a-zA-Z][a-zA-Z0-9+.-]*://[^/\s:@]+:[^/\s@]+@[^\s]+`),
	},
	{
		name: "private_key_assignment",
		re:   regexp.MustCompile(`(?i)\b(?:private_key|signing_key|master_key|encryption_key)\s*[:=]\s*['"]?[^\s'"]{8,}['"]?`),
	},
	{
		name: "api_key_assignment",
		re:   regexp.MustCompile(`(?i)\b(?:api_key|apikey|access_token|auth_token|client_secret)\s*[:=]\s*['"]?[^\s'"]{8,}['"]?`),
	},
	{
		name: "password_assignment",
		re:   regexp.MustCompile(`(?i)\b(?:password|passwd|pwd|secret)\s*[:=]\s*['"]?[^\s'"]{4,}['"]?`),
	},
}

// RedactSecrets scans text for known secret patterns and replaces matches with [REDACTED:<type>].
// It returns the redacted text and a deduplicated list of secret types found.
func RedactSecrets(text string) (redacted string, foundTypes []string) {
	if text == "" {
		return text, nil
	}
	redacted = text
	seen := make(map[string]bool)

	for _, rule := range secretRules {
		if rule.re.MatchString(redacted) {
			if !seen[rule.name] {
				seen[rule.name] = true
				foundTypes = append(foundTypes, rule.name)
			}
			replacement := "[REDACTED:" + rule.name + "]"
			redacted = rule.re.ReplaceAllStringFunc(redacted, func(match string) string {
				if strings.HasPrefix(match, "[REDACTED:") {
					return match
				}
				return replacement
			})
		}
	}
	return redacted, foundTypes
}
