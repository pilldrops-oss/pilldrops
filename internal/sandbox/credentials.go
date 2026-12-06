package sandbox

// CredentialEnv names the variables that carry someone's own credential: the
// agent providers' keys and subscription token, and the common git tokens. A
// sandbox that changes hands loses them, as it loses the agent login files.
var CredentialEnv = []string{
	"ANTHROPIC_API_KEY", "ANTHROPIC_AUTH_TOKEN", "CLAUDE_CODE_OAUTH_TOKEN",
	"OPENAI_API_KEY", "CODEX_API_KEY", "GROK_API_KEY", "XAI_API_KEY", "AMP_API_KEY",
	"GITHUB_TOKEN", "GH_TOKEN", "GIT_TOKEN", "GITHUB_PERSONAL_ACCESS_TOKEN",
}
