package contacto

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
)

type resendTag struct {
	Name  string `json:"name"`
	Value string `json:"value"`
}

type resendEmail struct {
	From    string      `json:"from"`
	To      []string    `json:"to"`
	ReplyTo string      `json:"reply_to"`
	Subject string      `json:"subject"`
	HTML    string      `json:"html"`
	Text    string      `json:"text"`
	Tags    []resendTag `json:"tags"`
}

// sendEmail manda la consulta con la API de Resend (https://resend.com/docs/api-reference/emails/send-email).
func (s *Server) sendEmail(r *http.Request, cfg Config, c Consulta) error {
	if cfg.ResendAPIKey == "" {
		return errors.New("falta el secreto RESEND_API_KEY")
	}
	if len(cfg.MailTo) == 0 || cfg.MailFrom == "" {
		return errors.New("faltan las variables MAIL_TO o MAIL_FROM")
	}

	msg, err := RenderEmail(c, s.now())
	if err != nil {
		return fmt.Errorf("plantilla: %w", err)
	}

	from := cfg.MailFrom
	if cfg.MailFromName != "" {
		from = fmt.Sprintf("%s <%s>", cfg.MailFromName, cfg.MailFrom)
	}

	body, err := json.Marshal(resendEmail{
		From:    from,
		To:      cfg.MailTo,
		ReplyTo: c.Email,
		Subject: msg.Subject,
		HTML:    msg.HTML,
		Text:    msg.Text,
		Tags:    []resendTag{{Name: "tipo", Value: "consulta-web"}},
	})
	if err != nil {
		return err
	}

	endpoint := s.ResendURL
	if endpoint == "" {
		endpoint = defaultResendURL
	}
	req, err := http.NewRequestWithContext(r.Context(), http.MethodPost, endpoint, bytes.NewReader(body))
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "Bearer "+cfg.ResendAPIKey)
	req.Header.Set("Content-Type", "application/json")

	res, err := s.client().Do(req)
	if err != nil {
		return err
	}
	defer res.Body.Close()

	if res.StatusCode < 200 || res.StatusCode > 299 {
		detail, _ := io.ReadAll(io.LimitReader(res.Body, 2048))
		return fmt.Errorf("status %d: %s", res.StatusCode, detail)
	}
	return nil
}
