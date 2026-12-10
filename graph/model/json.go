package model

import (
	"encoding/json"
	"fmt"
	"io"

	"github.com/99designs/gqlgen/graphql"
)

// JSON is a document sent as it is: the bytes of an already-encoded JSON value, written into
// the response without a selection set.
//
// Output only. It exists for exports whose file format is the contract (zpaExport), so that a
// script reads `data.zpaExport` exactly as it would read the file. Nothing in the schema accepts
// it as an argument, and UnmarshalGQL refuses, so that a free-form input cannot slip past the
// typed arguments every other field validates.
type JSON json.RawMessage

// MarshalGQL writes the document. An empty value is written as null, which a non-null field
// would then report — that is a bug in the producer, and it should be loud.
func (j JSON) MarshalGQL(w io.Writer) {
	if len(j) == 0 {
		_, _ = io.WriteString(w, "null")
		return
	}
	_, _ = w.Write(j)
}

// UnmarshalGQL refuses: JSON is an output type.
func (j *JSON) UnmarshalGQL(any) error {
	return fmt.Errorf("JSON wird nur ausgegeben, nicht angenommen")
}

var (
	_ graphql.Marshaler   = JSON{}
	_ graphql.Unmarshaler = (*JSON)(nil)
)
