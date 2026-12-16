package core

import "context"

// Kunci pengaturan webhook yang bisa diubah dari halaman Pengaturan.
const (
	KunciWebhookURL    = "webhook_url"
	KunciWebhookSecret = "webhook_secret"
)

// WebhookURL: nilai dari halaman Pengaturan bila sudah diatur (kosong = nonaktif),
// selain itu BRIDGE_WEBHOOK_URL dari .env.
func (c *Core) WebhookURL(ctx context.Context) string {
	if v, ada, err := c.Store.Pengaturan(ctx, KunciWebhookURL); err == nil && ada {
		return v
	}
	return c.Cfg.WebhookURL
}

// WebhookSecret: secret khusus webhook bila sudah dibuat dari layar,
// selain itu BRIDGE_SECRET (perilaku lama).
func (c *Core) WebhookSecret(ctx context.Context) (secret string, khusus bool) {
	if v, ada, err := c.Store.Pengaturan(ctx, KunciWebhookSecret); err == nil && ada && v != "" {
		return v, true
	}
	return c.Cfg.Secret, false
}

// WebhookConf dipakai pengirim webhook (notify) setiap kali akan mengirim.
func (c *Core) WebhookConf(ctx context.Context) (url, secret string) {
	secret, _ = c.WebhookSecret(ctx)
	return c.WebhookURL(ctx), secret
}
