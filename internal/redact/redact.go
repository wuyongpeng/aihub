// Package redact 去掉正文里的敏感信息，用于落库前的请求和响应正文。
package redact

import "regexp"

// replace 是一条脱敏规则。前后缀分组用来避免把长数字串中间的一段误认成手机号。
type replace struct {
	re    *regexp.Regexp
	subst string
}

var patterns = []replace{
	{regexp.MustCompile(`(?i)\b(sk|key|token|api[_-]?key)[-_][a-z0-9]{8,}`), "[已隐藏]"},
	{regexp.MustCompile(`(?i)bearer\s+[a-z0-9._\-]{8,}`), "Bearer [已隐藏]"},
	{regexp.MustCompile(`[A-Za-z0-9._%+\-]+@[A-Za-z0-9.\-]+\.[A-Za-z]{2,}`), "[已隐藏]"},
	{regexp.MustCompile(`(^|\D)1[3-9]\d{9}($|\D)`), "$1[已隐藏]$2"},
	{regexp.MustCompile(`(^|\D)\d{17}[\dXx]($|\D)`), "$1[已隐藏]$2"},
	{regexp.MustCompile(`(?i)(api[_-]?key|x-api-key|authorization)["']?\s*[:=]\s*["']?[^\s"',}]{6,}`), "$1=[已隐藏]"},
}

// Text 返回脱敏后的文本。密钥、邮箱、手机号、身份证号会被替换成占位符。
func Text(s string) string {
	for _, p := range patterns {
		s = p.re.ReplaceAllString(s, p.subst)
	}
	return s
}
