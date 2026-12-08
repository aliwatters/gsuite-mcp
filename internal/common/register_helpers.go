package common

// WithAccountParam returns the standard account parameter used by all tools.
func WithAccountParam() ToolOption {
	return WithString("account", Description("Account label or email (uses default if omitted)"))
}

// WithPageToken returns the standard page_token parameter for paginated tools.
func WithPageToken() ToolOption {
	return WithString("page_token", Description("Token for pagination (from previous response)"))
}
