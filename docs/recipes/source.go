// Package recipes embeds the canonical Apps Script sources in this directory.
// internal/appsscript provisions these bytes so the uploaded script cannot
// drift from the reviewed recipe file.
package recipes

import _ "embed"

// GmailNewsletterRetentionSource is the full text of gmail-newsletter-retention.gs.
//
//go:embed gmail-newsletter-retention.gs
var GmailNewsletterRetentionSource string
