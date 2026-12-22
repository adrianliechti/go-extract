package reader

import (
	"bytes"
	"compress/lzw"
	"compress/zlib"
	"encoding/ascii85"
	"errors"
	"io"
	"testing"

	"github.com/adrianliechti/go-extract/internal/model"
	"github.com/adrianliechti/go-extract/internal/pdf/content"
)

func deflate(t *testing.T, plain []byte) []byte {
	t.Helper()
	var buf bytes.Buffer
	z := zlib.NewWriter(&buf)
	if _, err := z.Write(plain); err != nil {
		t.Fatal(err)
	}
	if err := z.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func TestStreamFilters(t *testing.T) {
	input := []byte("BT (Hello) Tj ET")
	compressed := deflate(t, input)
	data := make([]byte, ascii85.MaxEncodedLen(len(compressed)))
	n := ascii85.Encode(data, compressed)
	data = append(data[:n], '~', '>')
	f := &File{ctx: t.Context()}
	for _, tc := range []struct {
		filter content.Object
		data   []byte
		want   string
	}{
		{content.Array{content.Name("ASCII85Decode"), content.Name("FlateDecode")}, data, string(input)},
		{content.Name("Fl"), compressed, string(input)},
		{content.Name("ASCIIHexDecode"), []byte("41 42 4>"), "AB@"},
		{content.Name("RunLengthDecode"), []byte{1, 'A', 'B', 254, 'C', 128, 'X'}, "ABCCC"},
	} {
		stream := &content.Stream{Dict: content.Dict{"Filter": tc.filter}, Raw: tc.data}
		got, err := f.Stream(stream)
		if err != nil || string(got) != tc.want {
			t.Errorf("%v: got %q, %v", tc.filter, got, err)
		}
		before := f.decoded
		if _, err := f.Stream(stream); err != nil || f.decoded != before {
			t.Fatalf("cache failed for %v", tc.filter)
		}
	}
}

func TestMalformedAndOversizeStreams(t *testing.T) {
	input := []byte("BT (partial) Tj ET")
	damaged := deflate(t, input)
	damaged[len(damaged)-1] ^= 1
	stream := &content.Stream{Dict: content.Dict{"Filter": content.Name("FlateDecode")}, Raw: damaged}
	f := &File{ctx: t.Context()}
	got, err := f.Stream(stream)
	if !errors.Is(err, zlib.ErrChecksum) || !bytes.Equal(got, input) {
		t.Fatalf("bad checksum should return usable page prefix and error: %q, %v", got, err)
	}
	limited := &File{ctx: t.Context(), decoded: maxDecoded - 4}
	if _, err := limited.Stream(stream); !errors.Is(err, model.ErrResourceLimit) || !errors.Is(limited.Err(), model.ErrResourceLimit) {
		t.Fatalf("expected resource error, got %v, %v", err, limited.Err())
	}
	if _, err := decodeRunLength([]byte{255}, 5); !errors.Is(err, io.ErrUnexpectedEOF) {
		t.Fatalf("truncated run: %v", err)
	}
	if _, err := decodeRunLength([]byte{129, 'x'}, 5); !errors.Is(err, model.ErrResourceLimit) {
		t.Fatalf("oversize run: %v", err)
	}
}

func TestLZWCodeWidths(t *testing.T) {
	// The standard library writer uses EarlyChange=0.
	input := bytes.Repeat([]byte("ABCDEFGHIJKLMNOPQRSTUVWXYZhello, world!1234567890"), 600)
	var buf bytes.Buffer
	w := lzw.NewWriter(&buf, lzw.MSB, 8)
	if _, err := w.Write(input); err != nil {
		t.Fatal(err)
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	out, err := decodeLZW(buf.Bytes(), false, len(input))
	if err != nil || !bytes.Equal(input, out) {
		t.Fatalf("late width change: got %d bytes, %v", len(out), err)
	}
	if _, err := decodeLZW(buf.Bytes(), false, 23); !errors.Is(err, model.ErrResourceLimit) {
		t.Fatalf("LZW bound: %v", err)
	}

	// A clear code followed by 254 single-byte literals fills the first
	// 9-bit dictionary for PDF's default EarlyChange=1. Then use 10 bits.
	var packed []byte
	var acc uint32
	var n uint
	add := func(code, width uint) {
		acc = acc<<width | uint32(code)
		n += width
		for n >= 8 {
			n -= 8
			packed = append(packed, byte(acc>>n))
		}
	}
	add(256, 9)
	for range 254 {
		add('a', 9)
	}
	add('b', 10)
	add(257, 10)
	add(0, 7)
	want := append(bytes.Repeat([]byte{'a'}, 254), 'b')
	out, err = decodeLZW(packed, true, len(want))
	if err != nil || !bytes.Equal(out, want) {
		t.Fatalf("early width change: got %d bytes, %v", len(out), err)
	}
}

func TestUnrelatedPredictorCannotMutateInput(t *testing.T) {
	f := &File{ctx: t.Context()}
	data := []byte{1, 2, 3}
	s := &content.Stream{Raw: data, Dict: content.Dict{
		"Filter": content.Name("Crypt"),
		"DecodeParms": content.Dict{
			"Name": content.Name("Identity"), "Predictor": content.Integer(2),
			"Columns": content.Integer(3),
		},
	}}
	got, err := f.Stream(s)
	if err != nil || !bytes.Equal(data, []byte{1, 2, 3}) || !bytes.Equal(got, data) {
		t.Fatalf("input = %v, decoded = %v, err = %v", data, got, err)
	}
}

func TestPredictors(t *testing.T) {
	for _, tc := range []struct {
		predictor, colors, cols int
		data, want              []byte
	}{
		{2, 2, 2, []byte{1, 2, 3, 4, 5, 6, 7, 8}, []byte{1, 2, 4, 6, 5, 6, 12, 14}},
		{15, 1, 3, []byte{0, 10, 20, 30, 1, 5, 5, 5, 2, 1, 2, 3, 3, 4, 5, 6, 4, 1, 1, 1},
			[]byte{10, 20, 30, 5, 10, 15, 6, 12, 18, 7, 14, 22, 8, 15, 23}},
	} {
		out, err := undoPredictor(tc.data, tc.predictor, tc.colors, tc.cols, 8)
		if err != nil || !bytes.Equal(out, tc.want) {
			t.Errorf("predictor %d: got %v, %v", tc.predictor, out, err)
		}
	}
	if _, err := undoPredictor([]byte{0}, 12, 1, 16, 8); err == nil {
		t.Fatal("truncated PNG predictor row accepted")
	}
}
