package application

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"fmt"
	"net/url"
	"strconv"
	"time"
)

// 机器人加签实现（钉钉/飞书）。
//
// 密钥来源 interim 语义（2026-12-07 决策，契约如实登记）：secret_ref 字段直接存放加签密钥本体，
// 与 endpoint 同级保护（入库、API 不回显、错误文案不外泄）；外部凭据系统落地后由解析层透明替换，
// sender 侧无感知。机器人未开启加签时 secret_ref 留空即可，行为与此前一致。

// dingtalkSignedURL 按钉钉加签算法生成签名 URL：
// stringToSign = timestamp(ms) + "\n" + secret，HMAC-SHA256(key=secret) 后 base64 并 url 编码，
// timestamp/sign 追加为查询参数。
func dingtalkSignedURL(endpoint, secret string, now time.Time) (string, error) {
	ts := strconv.FormatInt(now.UnixMilli(), 10)
	stringToSign := ts + "\n" + secret
	mac := hmac.New(sha256.New, []byte(secret))
	mac.Write([]byte(stringToSign))
	sign := base64.StdEncoding.EncodeToString(mac.Sum(nil))

	u, err := url.Parse(endpoint)
	if err != nil {
		return "", fmt.Errorf("endpoint is not a valid URL")
	}
	q := u.Query()
	q.Set("timestamp", ts)
	q.Set("sign", sign)
	u.RawQuery = q.Encode()
	return u.String(), nil
}

// feishuSignPayload 按飞书加签算法生成签名：
// 以 timestamp(s) + "\n" + secret 为 HMAC 密钥、空串为消息，base64 输出。
// 飞书签名字段在消息体内而非 URL。
func feishuSignPayload(secret string, now time.Time) (timestamp, sign string) {
	ts := strconv.FormatInt(now.Unix(), 10)
	key := ts + "\n" + secret
	mac := hmac.New(sha256.New, []byte(key))
	mac.Write([]byte{})
	return ts, base64.StdEncoding.EncodeToString(mac.Sum(nil))
}
