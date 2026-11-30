package middleware

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"regexp"
	"sort"
	"strings"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"

	"sso-server/internal/repository"
)

// Audit 写操作审计中间件：对所有非 GET 请求记录 operation_log。
// 必须挂在 JWTAuth 之后，能从 ctx 拿到 user_id / username。
func Audit(logRepo *repository.LogRepository) gin.HandlerFunc {
	return func(c *gin.Context) {
		requestSummary := summarizeRequestBody(c)
		w := &captureWriter{ResponseWriter: c.Writer, limit: 2048}
		c.Writer = w
		c.Next()
		method := c.Request.Method
		if method == "GET" || method == "OPTIONS" || method == "HEAD" {
			return
		}
		path := c.FullPath()
		if path == "" {
			path = c.Request.URL.Path
		}
		// 活跃心跳是内部保活请求，不作为后台操作记录。
		if path == "/api/v1/auth/activity" {
			return
		}
		// 不记录健康检查 / 探针
		if strings.HasPrefix(path, "/api/v1/health") {
			return
		}

		resourceType, resourceID, action := describe(method, path, c)
		if resourceType == "" {
			return
		}

		var uid *uuid.UUID
		if v, ok := c.Get("user_id"); ok {
			if s, ok := v.(string); ok {
				if id, err := uuid.Parse(s); err == nil {
					uid = &id
				}
			}
		}
		username, _ := c.Get("username")
		uname, _ := username.(string)

		output := normalizeOutput(w.body.String(), c.Writer.Header().Get("Content-Type"))
		if requestSummary != "" {
			output = "请求参数：" + requestSummary
			if result := normalizeOutput(w.body.String(), c.Writer.Header().Get("Content-Type")); result != "" && result != "ok" {
				output += "；结果：" + result
			}
			output = truncateRunes(output, 2000)
		}

		logRepo.RecordOperation(
			uid,
			uname,
			action,
			resourceType,
			resourceID,
			describeAction(method, resourceType, resourceID, path),
			output,
			c.ClientIP(),
			c.Writer.Status(),
		)
	}
}

// summarizeRequestBody records submitted JSON values for audit readability.
// Secret-looking fields are explicitly masked before anything reaches the log.
func summarizeRequestBody(c *gin.Context) string {
	contentType := strings.ToLower(c.GetHeader("Content-Type"))
	if !strings.Contains(contentType, "application/json") || c.Request.Body == nil || c.Request.ContentLength < 0 || c.Request.ContentLength > 64*1024 {
		return ""
	}
	raw, err := io.ReadAll(c.Request.Body)
	if err != nil {
		return ""
	}
	c.Request.Body = io.NopCloser(bytes.NewReader(raw))
	var payload any
	if json.Unmarshal(raw, &payload) != nil {
		return ""
	}
	fields := make([]string, 0, 16)
	appendAuditFields(&fields, "", payload)
	if len(fields) > 30 {
		fields = append(fields[:30], "…")
	}
	return strings.Join(fields, "; ")
}

func appendAuditFields(fields *[]string, prefix string, value any) {
	if len(*fields) >= 31 {
		return
	}
	switch typed := value.(type) {
	case map[string]any:
		keys := make([]string, 0, len(typed))
		for key := range typed {
			keys = append(keys, key)
		}
		sort.Strings(keys)
		for _, key := range keys {
			name := key
			if prefix != "" {
				name = prefix + "." + key
			}
			if isSensitiveAuditField(key) {
				*fields = append(*fields, name+"=[已隐藏]")
				continue
			}
			appendAuditFields(fields, name, typed[key])
		}
	case []any:
		if prefix != "" {
			*fields = append(*fields, fmt.Sprintf("%s[%d项]", prefix, len(typed)))
		}
	default:
		if prefix == "" {
			return
		}
		encoded, err := json.Marshal(typed)
		if err != nil {
			return
		}
		*fields = append(*fields, prefix+"="+truncateRunes(string(encoded), 120))
	}
}

func isSensitiveAuditField(key string) bool {
	key = strings.ToLower(strings.ReplaceAll(strings.ReplaceAll(key, "-", "_"), " ", "_"))
	for _, marker := range []string{"password", "secret", "token", "credential", "authorization", "api_key", "apikey", "access_key", "accesskey", "private_key", "privatekey"} {
		if strings.Contains(key, marker) {
			return true
		}
	}
	return key == "key" || strings.HasSuffix(key, "_key")
}

func truncateRunes(value string, limit int) string {
	runes := []rune(value)
	if len(runes) <= limit {
		return value
	}
	return string(runes[:limit]) + "…"
}

type captureWriter struct {
	gin.ResponseWriter
	body  bytes.Buffer
	limit int
}

func (w *captureWriter) Write(data []byte) (int, error) {
	if w.limit > 0 && w.body.Len() < w.limit {
		remain := w.limit - w.body.Len()
		if remain > len(data) {
			remain = len(data)
		}
		_, _ = w.body.Write(data[:remain])
	}
	return w.ResponseWriter.Write(data)
}

func (w *captureWriter) WriteString(s string) (int, error) {
	return w.Write([]byte(s))
}

func normalizeOutput(body, contentType string) string {
	body = strings.TrimSpace(body)
	if body == "" {
		return ""
	}
	ct := strings.ToLower(contentType)
	if !strings.Contains(ct, "json") && !strings.Contains(ct, "text") && !strings.Contains(ct, "xml") && !strings.Contains(ct, "html") {
		return body
	}
	var anyVal any
	if err := json.Unmarshal([]byte(body), &anyVal); err != nil {
		return body
	}
	switch v := anyVal.(type) {
	case map[string]any:
		if msg, ok := v["message"]; ok {
			if s, ok := msg.(string); ok && s != "" {
				return s
			}
		}
		if data, ok := v["data"]; ok {
			if b, err := json.Marshal(data); err == nil {
				return string(b)
			}
		}
		if b, err := json.Marshal(v); err == nil {
			return string(b)
		}
	}
	return body
}

// 把 /api/v1/users/:id/roles 这种路径切成 (resourceType, resourceID, action)
// 规则：去掉前缀 /api/v1，第一个段是资源类型，紧跟的 UUID 是 ID，其余拼成 action。
var uuidRe = regexp.MustCompile(`^[0-9a-fA-F-]{36}$`)

func describe(method, fullPath string, c *gin.Context) (resourceType, resourceID, action string) {
	p := strings.TrimPrefix(fullPath, "/api/v1/")
	p = strings.TrimPrefix(p, "/")
	segs := strings.Split(p, "/")
	if len(segs) == 0 {
		return "", "", ""
	}
	resourceType = segs[0]
	verbs := []string{}
	for i := 1; i < len(segs); i++ {
		s := segs[i]
		// 路径中的 :id 占位符 → 取实际值
		if strings.HasPrefix(s, ":") {
			actual := c.Param(strings.TrimPrefix(s, ":"))
			if uuidRe.MatchString(actual) {
				resourceID = actual
			} else if actual != "" && resourceID == "" {
				resourceID = actual
			}
			continue
		}
		verbs = append(verbs, s)
	}
	suffix := strings.Join(verbs, ".")
	switch {
	case suffix != "":
		action = strings.ToLower(method) + "." + suffix
	case method == "POST":
		action = "create"
	case method == "PUT", method == "PATCH":
		action = "update"
	case method == "DELETE":
		action = "delete"
	default:
		action = strings.ToLower(method)
	}
	return
}

func describeAction(method, resType, resID, path string) string {
	if resID != "" {
		return method + " " + resType + "/" + resID + " (" + path + ")"
	}
	return method + " " + resType + " (" + path + ")"
}
