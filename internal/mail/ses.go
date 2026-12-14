// Package mail 通过腾讯云邮件推送发送验证码。
package mail

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"

	"github.com/tencentcloud/tencentcloud-sdk-go/tencentcloud/common"
	"github.com/tencentcloud/tencentcloud-sdk-go/tencentcloud/common/profile"
	ses "github.com/tencentcloud/tencentcloud-sdk-go/tencentcloud/ses/v20201002"
)

// ErrNotConfigured 表示发信所需的密钥、发信地址或模板尚未配置。
var ErrNotConfigured = errors.New("邮件服务未配置")

// Sender 发送一封验证码邮件。
type Sender interface {
	SendCode(ctx context.Context, toEmail, code, scene string) error
}

// SESConfig 是腾讯云邮件推送的发信参数。密钥只来自环境变量。
type SESConfig struct {
	SecretID   string
	SecretKey  string
	Region     string
	FromEmail  string
	FromName   string
	TemplateID int
}

// SES 使用腾讯云 SES 模板发送验证码。
type SES struct {
	cfg SESConfig
}

func NewSES(cfg SESConfig) *SES {
	if cfg.Region == "" {
		cfg.Region = "ap-guangzhou"
	}
	if cfg.FromName == "" {
		cfg.FromName = "TokenFlux"
	}
	return &SES{cfg: cfg}
}

func (s *SES) Configured() bool {
	return s != nil && s.cfg.SecretID != "" && s.cfg.SecretKey != "" && s.cfg.FromEmail != "" && s.cfg.TemplateID > 0
}

func (s *SES) SendCode(ctx context.Context, toEmail, code, scene string) error {
	if !s.Configured() {
		return ErrNotConfigured
	}
	credential := common.NewCredential(s.cfg.SecretID, s.cfg.SecretKey)
	client, err := ses.NewClient(credential, s.cfg.Region, profile.NewClientProfile())
	if err != nil {
		return err
	}
	subject := fmt.Sprintf("【%s】登录验证码", s.cfg.FromName)
	if scene == "reset_password" {
		subject = fmt.Sprintf("【%s】重置密码验证码", s.cfg.FromName)
	}
	data, err := json.Marshal(map[string]string{"code": code})
	if err != nil {
		return err
	}
	req := ses.NewSendEmailRequest()
	req.FromEmailAddress = common.StringPtr(fmt.Sprintf("%s <%s>", s.cfg.FromName, s.cfg.FromEmail))
	req.Destination = common.StringPtrs([]string{toEmail})
	req.Subject = common.StringPtr(subject)
	req.Template = &ses.Template{
		TemplateID:   common.Uint64Ptr(uint64(s.cfg.TemplateID)),
		TemplateData: common.StringPtr(string(data)),
	}
	_, err = client.SendEmailWithContext(ctx, req)
	return err
}
