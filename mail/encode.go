package mail

import (
	"encoding/base64"
	"strings"
)

// wrapBase64 codifica el cuerpo en líneas de 76 caracteres, como exige MIME.
func wrapBase64(body string) string {
	encoded := base64.StdEncoding.EncodeToString([]byte(body))
	var out strings.Builder
	for len(encoded) > 76 {
		out.WriteString(encoded[:76] + "\r\n")
		encoded = encoded[76:]
	}
	out.WriteString(encoded + "\r\n")
	return out.String()
}
