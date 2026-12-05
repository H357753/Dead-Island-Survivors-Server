// 本文件是 HTTP 访问日志：给每个请求记一行 REQ，包含方法、路径、状态码、
// 耗时、响应字节、请求体摘要；4xx/5xx 再带一小段响应体。
//
// 目的：进程被杀后还能查到“客户端到底调了什么、服务端怎么回的”。
// 请求体只留前 1KB（JSON 够用），响应体只留错误响应，避免日志膨胀。
package native

import (
	"io"
	"net/http"
	"strings"
)

const (
	bodyCaptureLimit    = 1024     // 请求体摘要上限
	bodyEagerLimit      = 64 << 10 // 超过这个长度的请求体不做预读（存档上传等）
	previewCaptureLimit = 512      // 错误响应摘要上限
)

// statusWriter 捕获状态码、响应字节数与错误响应片段。
// 必须保留 http.Flusher：SSE 路由会断言 w.(http.Flusher)。
type statusWriter struct {
	http.ResponseWriter
	status  int
	bytes   int
	preview []byte
}

func (w *statusWriter) WriteHeader(code int) {
	if w.status == 0 {
		w.status = code
	}
	w.ResponseWriter.WriteHeader(code)
}

func (w *statusWriter) Write(p []byte) (int, error) {
	if w.status == 0 {
		w.status = http.StatusOK
	}
	w.bytes += len(p)
	if w.status >= 400 && len(w.preview) < previewCaptureLimit {
		take := min(len(p), previewCaptureLimit-len(w.preview))
		w.preview = append(w.preview, p[:take]...)
	}
	return w.ResponseWriter.Write(p)
}

// Flush 透传 SSE 需要的刷新能力。
func (w *statusWriter) Flush() {
	if f, ok := w.ResponseWriter.(http.Flusher); ok {
		f.Flush()
	}
}

// previewText 返回错误响应摘要（压成一行）。
func (w *statusWriter) previewText() string {
	if len(w.preview) == 0 {
		return ""
	}
	return oneLine(string(w.preview))
}

// bodyCapture 预读请求体前 N 字节做日志，再把它们拼回去交给业务。
//
// 必须预读而不是“读的时候顺便截留”：未命中的路由根本不会读 body，
// 那样 501 请求就看不到客户端发了什么。超过 bodyEagerLimit 的请求体
// 不预读（存档上传），只跳过日志。
type bodyCapture struct {
	head      []byte
	rest      io.ReadCloser
	off       int
	truncated bool
}

// captureRequestBody 按 Content-Length 决定是否预读，返回可读摘要的包装。
func captureRequestBody(r *http.Request) *bodyCapture {
	if r.Body == nil || r.Body == http.NoBody {
		return nil
	}
	if r.ContentLength <= 0 || r.ContentLength > bodyEagerLimit {
		return nil
	}
	b := &bodyCapture{rest: r.Body, head: make([]byte, bodyCaptureLimit)}
	n, _ := io.ReadFull(b.rest, b.head)
	b.head = b.head[:n]
	b.truncated = r.ContentLength > int64(n)
	r.Body = b
	return b
}

// Read 先吐预读的前缀，再透传剩余请求体。
func (b *bodyCapture) Read(p []byte) (int, error) {
	if b.off < len(b.head) {
		n := copy(p, b.head[b.off:])
		b.off += n
		return n, nil
	}
	return b.rest.Read(p)
}

// Close 关闭底层请求体。
func (b *bodyCapture) Close() error { return b.rest.Close() }

// text 返回请求体摘要；空体返回空串。
func (b *bodyCapture) text() string {
	if b == nil || len(b.head) == 0 {
		return ""
	}
	s := oneLine(string(b.head))
	if b.truncated {
		s += "…"
	}
	return s
}

// oneLine 把多行文本压成一行，避免一条日志被 JSON 换行拆散。
func oneLine(s string) string {
	s = strings.ReplaceAll(s, "\r", "")
	s = strings.ReplaceAll(s, "\n", " ")
	return strings.TrimSpace(s)
}
