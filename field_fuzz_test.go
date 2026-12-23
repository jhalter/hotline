package hotline

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// FuzzUnmarshalFields feeds raw untrusted bytes to the field list decoder. If decoding succeeds,
// re-encoding must reproduce exactly the bytes that were consumed.
func FuzzUnmarshalFields(f *testing.F) {
	f.Add([]byte{0, 1, 0x00, 0x65, 0x00, 0x03, 0x68, 0x61, 0x69})       // FieldData "hai"
	f.Add([]byte{0, 2, 0x00, 0x65, 0x00, 0x00, 0x00, 0x66, 0x00, 0x00}) // two empty fields
	f.Add([]byte{0, 1, 0x00, 0x65, 0xff, 0xff})                         // declared size larger than input
	f.Add([]byte{0xff, 0xff})                                           // more fields declared than present
	f.Add([]byte{0, 0})

	f.Fuzz(func(t *testing.T, data []byte) {
		fields, err := UnmarshalFields(data)
		if err != nil {
			assert.Nil(t, fields)
			return
		}
		encoded, err := MarshalFields(fields)
		require.NoError(t, err)
		require.LessOrEqual(t, len(encoded), len(data))
		assert.Equal(t, data[:len(encoded)], encoded, "re-encoding decoded fields must reproduce the consumed bytes")
	})
}

// FuzzFieldUnmarshal feeds raw untrusted bytes to the Field decoder. If decoding succeeds,
// re-encoding must reproduce exactly the bytes that were consumed.
func FuzzFieldUnmarshal(f *testing.F) {
	f.Add([]byte{0x00, 0x65, 0x00, 0x03, 0x68, 0x61, 0x69}) // FieldData "hai"
	f.Add([]byte{0x00, 0x65, 0x00, 0x00})                   // empty data
	f.Add([]byte{0x00, 0x65, 0xff, 0xff, 0x00})             // declared size overruns buffer

	f.Fuzz(func(t *testing.T, data []byte) {
		var field Field
		if err := field.UnmarshalBinary(data); err != nil {
			return
		}
		n := minFieldLen + len(field.Data) // the bytes the field occupies

		encoded, err := field.MarshalBinary()
		require.NoError(t, err)
		assert.Equal(t, data[:n], encoded, "re-encoding a decoded field must reproduce the consumed bytes")
	})
}

// TestField_RoundTrip pins encode→decode symmetry for fields built with NewField.
func TestField_RoundTrip(t *testing.T) {
	tests := []struct {
		name  string
		field Field
	}{
		{name: "with data", field: NewField(FieldData, []byte("hello"))},
		{name: "empty data", field: NewField(FieldUserPassword, []byte{})},
		{name: "binary data", field: NewField(FieldUserIconID, []byte{0x07, 0xd1})},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			encoded, err := tt.field.MarshalBinary()
			require.NoError(t, err)

			var decoded Field
			require.NoError(t, decoded.UnmarshalBinary(encoded))
			assert.Equal(t, tt.field.Type, decoded.Type)
			assert.Equal(t, tt.field.Data, decoded.Data)
		})
	}
}
