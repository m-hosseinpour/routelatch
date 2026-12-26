package control

import (
	"encoding/base64"
	"encoding/json"
	"errors"

	"routelatch/internal/contract"
)

const poolCursorStart = "start"

// poolRecordCursor is the stable position of one record in the pool order
// (Order, then ID). Unlike an index into a freshly built slice, this key stays
// valid when records before or after it are inserted or removed between pages.
type poolRecordCursor struct {
	Order int               `json:"order"`
	ID    contract.RecordID `json:"id"`
}

func parsePoolCursor(token string) (*poolRecordCursor, error) {
	if token == "" || token == poolCursorStart {
		return nil, nil
	}
	raw, err := base64.RawURLEncoding.DecodeString(token)
	if err != nil {
		return nil, err
	}
	var cursor poolRecordCursor
	if err := json.Unmarshal(raw, &cursor); err != nil {
		return nil, err
	}
	if cursor.ID == "" {
		return nil, errors.New("empty record id in cursor")
	}
	return &cursor, nil
}

func encodePoolCursor(rec contract.Record) string {
	raw, _ := json.Marshal(poolRecordCursor{Order: rec.Order, ID: rec.ID})
	return base64.RawURLEncoding.EncodeToString(raw)
}

func poolRecordAfterCursor(rec contract.Record, cursor *poolRecordCursor) bool {
	if cursor == nil {
		return true
	}
	if rec.Order != cursor.Order {
		return rec.Order > cursor.Order
	}
	return string(rec.ID) > string(cursor.ID)
}
