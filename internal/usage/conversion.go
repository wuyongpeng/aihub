package usage

// Conversion 记录一次调用的协议路径：客户端协议、上游协议，以及直通或转换。
type Conversion struct {
	ClientProtocol   string `json:"client_protocol"`
	UpstreamProtocol string `json:"upstream_protocol"`
	Mode             string `json:"mode"` // direct | convert
	Detail           string `json:"detail,omitempty"`
}
