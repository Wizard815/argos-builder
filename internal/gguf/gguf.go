// Package gguf reads the few header fields of a GGUF model file that a
// launch profile needs: the architecture, its shape (for a KV cache estimate),
// the context it was trained for and the quant written into the file.
//
// Only the metadata block is read, and reading stops at the tokenizer once
// everything needed has been seen, so a model of many gigabytes on a network
// share costs a few kilobytes. Ported from Argos's builder (gguf.py).
package gguf

import (
	"bufio"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"math"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
)

// Info is what one GGUF file says about itself. Zero values mean "not in the file".
type Info struct {
	Arch        string `json:"arch"`
	Name        string `json:"name,omitempty"`       // general.name
	SizeLabel   string `json:"size_label,omitempty"` // general.size_label ("8B", "30B-A3B")
	FileType    int    `json:"file_type"`            // general.file_type, -1 when missing
	Quant       string `json:"quant,omitempty"`      // FileType as a name ("Q4_K_M")
	Layers      int    `json:"layers,omitempty"`
	Heads       int    `json:"heads,omitempty"`
	KVHeads     int    `json:"kv_heads,omitempty"`
	KeyLen      int    `json:"key_len,omitempty"`
	ValueLen    int    `json:"value_len,omitempty"`
	AttnLayers  int    `json:"attn_layers,omitempty"` // layers that keep a KV cache
	TrainCtx    int    `json:"train_ctx,omitempty"`
	SWAWindow   int    `json:"swa_window,omitempty"`
	SWALayers   int    `json:"swa_layers,omitempty"`
	Experts     int    `json:"experts,omitempty"`      // expert_count (MoE)
	ExpertsUsed int    `json:"experts_used,omitempty"` // expert_used_count
	Projector   bool   `json:"projector,omitempty"`    // a vision/audio projector (mmproj), not a model
}

const (
	tUint8 = iota
	tInt8
	tUint16
	tInt16
	tUint32
	tInt32
	tFloat32
	tBool
	tString
	tArray
	tUint64
	tInt64
	tFloat64
)

var scalarSize = map[uint32]int64{
	tUint8: 1, tInt8: 1, tUint16: 2, tInt16: 2, tUint32: 4, tInt32: 4,
	tFloat32: 4, tBool: 1, tUint64: 8, tInt64: 8, tFloat64: 8,
}

// keys we want, as suffixes after "<arch>."
var want = map[string]bool{
	"block_count": true, "attention.head_count": true, "attention.head_count_kv": true,
	"attention.key_length": true, "attention.value_length": true, "embedding_length": true,
	"full_attention_interval": true, "context_length": true, "attention.sliding_window": true,
	"attention.sliding_window_pattern": true, "expert_count": true, "expert_used_count": true,
}

var needed = []string{"block_count", "attention.head_count", "embedding_length"}

// ErrNotGGUF is returned for a file that does not start with the GGUF magic.
var ErrNotGGUF = errors.New("not a GGUF file")

type reader struct {
	r   *bufio.Reader
	buf [8]byte
}

func (rd *reader) u32() (uint32, error) {
	if _, err := io.ReadFull(rd.r, rd.buf[:4]); err != nil {
		return 0, err
	}
	return binary.LittleEndian.Uint32(rd.buf[:4]), nil
}

func (rd *reader) u64() (uint64, error) {
	if _, err := io.ReadFull(rd.r, rd.buf[:8]); err != nil {
		return 0, err
	}
	return binary.LittleEndian.Uint64(rd.buf[:8]), nil
}

func (rd *reader) skip(n int64) error {
	if n < 0 || n > 1<<40 {
		return errors.New("bad length")
	}
	_, err := rd.r.Discard(int(n))
	return err
}

func (rd *reader) str() (string, error) {
	n, err := rd.u64()
	if err != nil {
		return "", err
	}
	if n > 1<<24 {
		return "", errors.New("string too long")
	}
	b := make([]byte, n)
	if _, err := io.ReadFull(rd.r, b); err != nil {
		return "", err
	}
	return string(b), nil
}

// scalar reads one scalar as a float64 (good enough for counts and lengths).
func (rd *reader) scalar(t uint32) (float64, error) {
	size := scalarSize[t]
	if _, err := io.ReadFull(rd.r, rd.buf[:size]); err != nil {
		return 0, err
	}
	b := rd.buf[:size]
	switch t {
	case tUint8:
		return float64(b[0]), nil
	case tInt8:
		return float64(int8(b[0])), nil
	case tBool:
		if b[0] != 0 {
			return 1, nil
		}
		return 0, nil
	case tUint16:
		return float64(binary.LittleEndian.Uint16(b)), nil
	case tInt16:
		return float64(int16(binary.LittleEndian.Uint16(b))), nil
	case tUint32:
		return float64(binary.LittleEndian.Uint32(b)), nil
	case tInt32:
		return float64(int32(binary.LittleEndian.Uint32(b))), nil
	case tFloat32:
		return float64(math.Float32frombits(binary.LittleEndian.Uint32(b))), nil
	case tUint64:
		return float64(binary.LittleEndian.Uint64(b)), nil
	case tInt64:
		return float64(int64(binary.LittleEndian.Uint64(b))), nil
	case tFloat64:
		return math.Float64frombits(binary.LittleEndian.Uint64(b)), nil
	}
	return 0, fmt.Errorf("unknown scalar type %d", t)
}

// value is a scalar, a string, a small scalar array, or nil for anything else.
type value struct {
	num  float64
	str  string
	list []float64
	kind byte // 'n', 's', 'l', 0
}

func (rd *reader) value(t uint32) (value, error) {
	switch {
	case scalarSize[t] > 0:
		n, err := rd.scalar(t)
		return value{num: n, kind: 'n'}, err
	case t == tString:
		s, err := rd.str()
		return value{str: s, kind: 's'}, err
	case t == tArray:
		et, err := rd.u32()
		if err != nil {
			return value{}, err
		}
		count, err := rd.u64()
		if err != nil {
			return value{}, err
		}
		if scalarSize[et] > 0 && count <= 4096 { // per-layer head counts and the like
			out := make([]float64, 0, count)
			for i := uint64(0); i < count; i++ {
				n, err := rd.scalar(et)
				if err != nil {
					return value{}, err
				}
				out = append(out, n)
			}
			return value{list: out, kind: 'l'}, nil
		}
		return value{}, rd.skipArray(et, count)
	}
	return value{}, fmt.Errorf("unknown value type %d", t)
}

func (rd *reader) skipArray(et uint32, count uint64) error {
	if s := scalarSize[et]; s > 0 {
		return rd.skip(s * int64(count))
	}
	for i := uint64(0); i < count; i++ {
		if err := rd.skipValue(et); err != nil {
			return err
		}
	}
	return nil
}

func (rd *reader) skipValue(t uint32) error {
	switch {
	case scalarSize[t] > 0:
		return rd.skip(scalarSize[t])
	case t == tString:
		n, err := rd.u64()
		if err != nil {
			return err
		}
		return rd.skip(int64(n))
	case t == tArray:
		et, err := rd.u32()
		if err != nil {
			return err
		}
		count, err := rd.u64()
		if err != nil {
			return err
		}
		return rd.skipArray(et, count)
	}
	return fmt.Errorf("unknown value type %d", t)
}

func (v value) int() int {
	switch v.kind {
	case 'n':
		return int(v.num)
	case 'l':
		m := 0.0
		for _, x := range v.list {
			m = math.Max(m, x)
		}
		return int(m)
	case 's':
		n, _ := strconv.Atoi(v.str)
		return n
	}
	return 0
}

// Read returns the header facts of one GGUF file.
func Read(path string) (Info, error) {
	f, err := os.Open(path)
	if err != nil {
		return Info{}, err
	}
	defer f.Close()
	return read(f)
}

func read(r io.Reader) (Info, error) {
	info := Info{FileType: -1}
	rd := &reader{r: bufio.NewReaderSize(r, 64<<10)}
	var magic [4]byte
	if _, err := io.ReadFull(rd.r, magic[:]); err != nil || string(magic[:]) != "GGUF" {
		return info, ErrNotGGUF
	}
	version, err := rd.u32()
	if err != nil {
		return info, err
	}
	if version < 2 {
		return info, fmt.Errorf("GGUF version %d is too old", version)
	}
	if _, err := rd.u64(); err != nil { // tensor count
		return info, err
	}
	nkv, err := rd.u64()
	if err != nil {
		return info, err
	}
	found := map[string]value{}
	for i := uint64(0); i < nkv; i++ {
		key, err := rd.str()
		if err != nil {
			return info, err
		}
		t, err := rd.u32()
		if err != nil {
			return info, err
		}
		switch key {
		case "general.architecture", "general.name", "general.size_label", "general.file_type":
			v, err := rd.value(t)
			if err != nil {
				return info, err
			}
			switch key {
			case "general.architecture":
				info.Arch = v.str
			case "general.name":
				info.Name = v.str
			case "general.size_label":
				info.SizeLabel = v.str
			case "general.file_type":
				info.FileType = v.int()
			}
			continue
		}
		// the architecture keys come before the tokenizer's huge arrays: stop there
		if strings.HasPrefix(key, "tokenizer.") && haveAll(found) {
			break
		}
		if info.Arch != "" && strings.HasPrefix(key, info.Arch+".") && want[key[len(info.Arch)+1:]] {
			v, err := rd.value(t)
			if err != nil {
				return info, err
			}
			found[key[len(info.Arch)+1:]] = v
			continue
		}
		if err := rd.skipValue(t); err != nil {
			return info, err
		}
	}
	summarize(&info, found)
	info.Quant = QuantName(info.FileType)
	info.Projector = info.Arch == "clip" || info.Arch == "mmproj"
	return info, nil
}

func haveAll(found map[string]value) bool {
	for _, k := range needed {
		if _, ok := found[k]; !ok {
			return false
		}
	}
	return true
}

func summarize(info *Info, found map[string]value) {
	info.TrainCtx = found["context_length"].int()
	info.Experts = found["expert_count"].int()
	info.ExpertsUsed = found["expert_used_count"].int()
	layers, emb, heads := found["block_count"].int(), found["embedding_length"].int(), found["attention.head_count"].int()
	if layers == 0 || heads == 0 || emb == 0 {
		return
	}
	info.Layers, info.Heads = layers, heads
	kv := found["attention.head_count_kv"]
	info.KVHeads = kv.int()
	if info.KVHeads == 0 {
		info.KVHeads = heads
	}
	info.KeyLen = found["attention.key_length"].int()
	if info.KeyLen == 0 {
		info.KeyLen = emb / heads
	}
	info.ValueLen = found["attention.value_length"].int()
	if info.ValueLen == 0 {
		info.ValueLen = info.KeyLen
	}
	info.AttnLayers = layers
	interval := found["full_attention_interval"].int()
	zeroKV := 0
	for _, n := range kv.list {
		if n == 0 {
			zeroKV++
		}
	}
	switch {
	case kv.kind == 'l' && zeroKV > 0:
		info.AttnLayers = len(kv.list) - zeroKV // layers with 0 KV heads keep no cache
	case interval > 1:
		info.AttnLayers = layers / interval
	}
	// sliding-window layers keep only the last window tokens
	info.SWAWindow = found["attention.sliding_window"].int()
	if info.SWAWindow > 0 {
		pattern := found["attention.sliding_window_pattern"]
		switch {
		case pattern.kind == 'l' && len(pattern.list) > 0:
			for _, x := range pattern.list {
				if x != 0 {
					info.SWALayers++
				}
			}
		default:
			n := pattern.int()
			if n <= 1 {
				n = 6 // llama.cpp's default for gemma
			}
			info.SWALayers = layers - layers/n
		}
		if info.SWALayers > info.AttnLayers {
			info.SWALayers = info.AttnLayers
		}
	}
}

// KVBytes estimates the KV cache for a context of ctx tokens with the given
// cache types (f16, q8_0, q4_0 …). It returns 0 when the shape is unknown.
func (i Info) KVBytes(ctx int, typeK, typeV string) int64 {
	if i.Layers == 0 || ctx <= 0 {
		return 0
	}
	full := int64(i.AttnLayers - i.SWALayers)
	swaCtx := ctx
	if i.SWAWindow > 0 && i.SWAWindow < ctx {
		swaCtx = i.SWAWindow
	}
	perTok := func(layers int64, n int) float64 {
		k := float64(i.KVHeads*i.KeyLen) * CacheBytes(typeK)
		v := float64(i.KVHeads*i.ValueLen) * CacheBytes(typeV)
		return float64(layers) * float64(n) * (k + v)
	}
	return int64(perTok(full, ctx) + perTok(int64(i.SWALayers), swaCtx))
}

// CacheBytes is the bytes per element of a KV cache type.
func CacheBytes(t string) float64 {
	switch strings.ToLower(strings.TrimSpace(t)) {
	case "f32":
		return 4
	case "q8_0":
		return 34.0 / 32
	case "q5_0":
		return 22.0 / 32
	case "q5_1":
		return 24.0 / 32
	case "q4_0":
		return 18.0 / 32
	case "q4_1":
		return 20.0 / 32
	case "iq4_nl":
		return 18.0 / 32
	}
	return 2 // f16, bf16, and the default
}

var quantNames = map[int]string{
	0: "F32", 1: "F16", 2: "Q4_0", 3: "Q4_1", 7: "Q8_0", 8: "Q5_0", 9: "Q5_1",
	10: "Q2_K", 11: "Q3_K_S", 12: "Q3_K_M", 13: "Q3_K_L", 14: "Q4_K_S", 15: "Q4_K_M",
	16: "Q5_K_S", 17: "Q5_K_M", 18: "Q6_K", 19: "IQ2_XXS", 20: "IQ2_XS", 21: "Q2_K_S",
	22: "IQ3_XS", 23: "IQ3_XXS", 24: "IQ1_S", 25: "IQ4_NL", 26: "IQ3_S", 27: "IQ3_M",
	28: "IQ2_S", 29: "IQ2_M", 30: "IQ4_XS", 31: "IQ1_M", 32: "BF16", 36: "TQ1_0",
	37: "TQ2_0", 38: "MXFP4",
}

// QuantName is llama.cpp's name for a general.file_type value, "" when unknown.
func QuantName(ft int) string {
	return quantNames[ft]
}

var splitRe = regexp.MustCompile(`(?i)^(.*)-(\d{5})-of-(\d{5})\.gguf$`)

// SplitPart reports whether a file name is part n of a split model, and the total.
func SplitPart(name string) (part, total int, ok bool) {
	m := splitRe.FindStringSubmatch(filepath.Base(name))
	if m == nil {
		return 0, 0, false
	}
	part, _ = strconv.Atoi(m[2])
	total, _ = strconv.Atoi(m[3])
	return part, total, true
}

// Parts lists every existing file of a split model, or just the path itself.
func Parts(path string) []string {
	m := splitRe.FindStringSubmatch(filepath.Base(path))
	if m == nil {
		return []string{path}
	}
	total, _ := strconv.Atoi(m[3])
	var out []string
	for i := 1; i <= total; i++ {
		p := filepath.Join(filepath.Dir(path), fmt.Sprintf("%s-%05d-of-%s.gguf", m[1], i, m[3]))
		if _, err := os.Stat(p); err == nil {
			out = append(out, p)
		}
	}
	return out
}
