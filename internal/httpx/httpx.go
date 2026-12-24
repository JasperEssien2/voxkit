// Package httpx holds the HTTP and URL values the providers share.
package httpx

import "encoding/base64"

// Header names.
const (
	HeaderAccept             = "Accept"
	HeaderAuthorization      = "Authorization"
	HeaderContentDisposition = "Content-Disposition"
	HeaderContentType        = "Content-Type"
)

// Authorization schemes, each followed by the credential.
const (
	AuthBearerPrefix = "Bearer "
	AuthTokenPrefix  = "Token "
)

// Media types.
const (
	MediaTypeJSON   = "application/json"
	ImageMIMEPrefix = "image/"
)

// URL schemes and their prefixes.
const (
	SchemeHTTP  = "http"
	SchemeHTTPS = "https"
	SchemeWS    = "ws"
	SchemeWSS   = "wss"

	SchemeSeparator = "://"

	PrefixHTTP  = SchemeHTTP + SchemeSeparator
	PrefixHTTPS = SchemeHTTPS + SchemeSeparator
	PrefixWS    = SchemeWS + SchemeSeparator
	PrefixWSS   = SchemeWSS + SchemeSeparator
)

const (
	dataURLPrefix    = "data:"
	dataURLSeparator = ";base64,"
)

// DataURL encodes data as a base64 data URL.
func DataURL(mimeType string, data []byte) string {
	return dataURLPrefix + mimeType + dataURLSeparator + base64.StdEncoding.EncodeToString(data)
}
