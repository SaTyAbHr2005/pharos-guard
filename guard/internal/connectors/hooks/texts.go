package hooks

import "strings"

// Texts turns lists of bytes into text. Some agents write the output of a tool in
// this way, and nobody could find a password in it.
func Texts(value any) any {
	switch value := value.(type) {
	case map[string]any:
		for name, one := range value {
			value[name] = Texts(one)
		}
	case []any:
		bytes := make([]byte, 0, len(value))
		for i, one := range value {
			if sign, ok := one.(float64); ok && sign >= 0 && sign <= 255 && sign == float64(byte(sign)) {
				bytes = append(bytes, byte(sign))
			}
			value[i] = Texts(one)
		}
		if len(value) > 0 && len(bytes) == len(value) {
			return strings.ToValidUTF8(string(bytes), "\uFFFD")
		}
	}
	return value
}
