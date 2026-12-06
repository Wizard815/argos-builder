package gguf

import (
	"bytes"
	"encoding/binary"
	"os"
)

// KV is one metadata entry for WriteFake. Value is a string, uint32, uint64,
// float32, bool, []int32 or []string.
type KV struct {
	Key   string
	Value any
}

// WriteFake writes a GGUF file with the given metadata, no tensors and pad
// bytes, so tests and the demo have model files without real weights.
func WriteFake(path string, kvs []KV, pad int) error {
	var b bytes.Buffer
	le := binary.LittleEndian
	str := func(s string) {
		_ = binary.Write(&b, le, uint64(len(s)))
		b.WriteString(s)
	}
	b.WriteString("GGUF")
	_ = binary.Write(&b, le, uint32(3))
	_ = binary.Write(&b, le, uint64(0))
	_ = binary.Write(&b, le, uint64(len(kvs)))
	for _, kv := range kvs {
		str(kv.Key)
		switch v := kv.Value.(type) {
		case string:
			_ = binary.Write(&b, le, uint32(tString))
			str(v)
		case uint32:
			_ = binary.Write(&b, le, uint32(tUint32))
			_ = binary.Write(&b, le, v)
		case uint64:
			_ = binary.Write(&b, le, uint32(tUint64))
			_ = binary.Write(&b, le, v)
		case float32:
			_ = binary.Write(&b, le, uint32(tFloat32))
			_ = binary.Write(&b, le, v)
		case bool:
			_ = binary.Write(&b, le, uint32(tBool))
			_ = binary.Write(&b, le, v)
		case []int32:
			_ = binary.Write(&b, le, uint32(tArray))
			_ = binary.Write(&b, le, uint32(tInt32))
			_ = binary.Write(&b, le, uint64(len(v)))
			for _, x := range v {
				_ = binary.Write(&b, le, x)
			}
		case []string:
			_ = binary.Write(&b, le, uint32(tArray))
			_ = binary.Write(&b, le, uint32(tString))
			_ = binary.Write(&b, le, uint64(len(v)))
			for _, x := range v {
				str(x)
			}
		}
	}
	b.Write(make([]byte, pad))
	return os.WriteFile(path, b.Bytes(), 0o644)
}

// FakeModel is the metadata of a small llama-like model, for tests and the demo.
func FakeModel(arch, name string, layers, heads, kvHeads, emb, ctx uint32, fileType uint32) []KV {
	return []KV{
		{"general.architecture", arch},
		{"general.name", name},
		{"general.file_type", fileType},
		{arch + ".block_count", layers},
		{arch + ".context_length", ctx},
		{arch + ".embedding_length", emb},
		{arch + ".attention.head_count", heads},
		{arch + ".attention.head_count_kv", kvHeads},
		{"tokenizer.ggml.tokens", []string{"<s>", "</s>", "a", "b"}},
	}
}
