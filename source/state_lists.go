package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
)

// Byte limits alone do not bound the allocation for a long array of tiny
// objects. Stop at the record's own limit, before growing the slice further.
// Null optional lists are compatible with old checkpoints, null entries are
// not valid file receipts, selection indices or completion flags.
func decodeStateList[T any](data []byte, limit int) ([]T, error) {
	if bytes.Equal(bytes.TrimSpace(data), []byte("null")) {
		return nil, nil
	}
	d := json.NewDecoder(bytes.NewReader(data))
	if tok, err := d.Token(); err != nil || tok != json.Delim('[') {
		return nil, errors.New("invalid state list")
	}
	// Use a conservative estimate for common receipts. Small lists should
	// not allocate space for the largest allowed batch or gallery.
	rows := make([]T, 0, min(limit, len(data)/128))
	var zero T
	var item *T
	for d.More() {
		if len(rows) >= limit {
			return nil, errors.New("too many state entries")
		}
		rows = append(rows, zero)
		// Decode into the final slot. JSON null resets item to nil.
		item = &rows[len(rows)-1]
		if err := d.Decode(&item); err != nil || item == nil {
			return nil, errors.New("invalid state entry")
		}
	}
	if tok, err := d.Token(); err != nil || tok != json.Delim(']') {
		return nil, errors.New("incomplete state list")
	}
	if _, err := d.Token(); err != io.EOF {
		return nil, errors.New("unexpected data after state list")
	}
	return rows, nil
}

type batchList[T any] []T

func (list *batchList[T]) UnmarshalJSON(data []byte) error {
	rows, err := decodeStateList[T](data, maxExpandedLinks)
	if err == nil {
		*list = rows
	}
	return err
}

type historyPictures []savedOutput

func (list *historyPictures) UnmarshalJSON(data []byte) error {
	rows, err := decodeStateList[savedOutput](data, dyMaxImages)
	if err == nil {
		*list = rows
	}
	return err
}
