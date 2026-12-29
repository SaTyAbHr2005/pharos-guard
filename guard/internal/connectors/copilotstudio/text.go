package copilotstudio

import (
	"encoding/json/jsontext"
	"encoding/json/v2"
)

// UnmarshalJSONFrom lets null be an empty text.
func (t *text) UnmarshalJSONFrom(decoder *jsontext.Decoder) error {
	if decoder.PeekKind() == 'n' {
		*t = ""
		return decoder.SkipValue()
	}
	return json.UnmarshalDecode(decoder, (*string)(t))
}
