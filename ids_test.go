package hotline

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestIDs_Bytes(t *testing.T) {
	assert.Equal(t, []byte{0x01, 0x02}, ClientID(0x0102).Bytes())
	assert.Equal(t, []byte{0x01, 0x02, 0x03, 0x04}, ChatID(0x01020304).Bytes())

	id, ok := ClientIDFromBytes(ClientID(7).Bytes())
	assert.True(t, ok)
	assert.Equal(t, ClientID(7), id)
	chat, ok := ChatIDFromBytes(ChatID(9).Bytes())
	assert.True(t, ok)
	assert.Equal(t, ChatID(9), chat)
}
