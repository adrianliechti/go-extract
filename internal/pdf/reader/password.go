package reader

import (
	"bytes"
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/md5" // Required by the legacy PDF standard security handler.
	"crypto/rc4" // Required for reading legacy PDF revisions 2 through 4.
	"crypto/sha256"
	"crypto/sha512"
	"crypto/subtle"
	"encoding/binary"

	"github.com/adrianliechti/go-extract/internal/pdf/content"
	"golang.org/x/text/unicode/norm"
)

// Standard password security handler, ISO 32000-2 §7.6.4. Only a verified
// user or owner password authorizes reading encrypted strings and streams.
// Other handlers, including certificate encryption, fail closed.
type security struct {
	key             []byte
	filters         content.Dict
	stringsMethod   content.Name
	streamMethod    content.Name
	encryptMetadata bool
}

func authenticate(ctx context.Context, d content.Dict, id, passwordBytes []byte) (*security, error) {
	if d["Filter"] != content.Name("Standard") {
		return nil, ErrEncrypted
	}
	revision, _ := content.Int(d["R"])
	owner, _ := d["O"].(content.String)
	user, _ := d["U"].(content.String)
	s := &security{encryptMetadata: d["EncryptMetadata"] != content.Bool(false)}
	switch revision {
	case 2, 3, 4:
		s.key = legacyKey(d, id, revision, passwordBytes, owner, user)
	case 5, 6:
		var err error
		s.key, err = modernKey(ctx, d, revision, passwordBytes, owner, user)
		if err != nil {
			return nil, err
		}
	}
	if s.key == nil {
		return nil, ErrEncrypted
	}
	s.stringsMethod, s.streamMethod = "V2", "V2"
	if revision >= 4 {
		s.filters, _ = d["CF"].(content.Dict)
		s.stringsMethod = s.method(d["StrF"])
		s.streamMethod = s.method(d["StmF"])
		if s.stringsMethod == "" || s.streamMethod == "" {
			return nil, ErrEncrypted
		}
	}
	return s, nil
}

func (s *security) method(value content.Object) content.Name {
	if value == nil || value == content.Name("Identity") {
		return "None"
	}
	name, _ := value.(content.Name)
	d, _ := s.filters[name].(content.Dict)
	method, _ := d["CFM"].(content.Name)
	switch method {
	case "V2", "AESV2", "AESV3", "None":
		return method
	}
	return ""
}

func modernKey(ctx context.Context, d content.Dict, revision int64, password, owner, user []byte) ([]byte, error) {
	if len(owner) != 48 || len(user) != 48 {
		return nil, ErrEncrypted
	}
	password = norm.NFKC.Bytes(password)
	password = password[:min(127, len(password))]
	for _, auth := range []struct {
		record, extra []byte
		keyField      content.Name
	}{{user, nil, "UE"}, {owner, user, "OE"}} {
		hash, err := passwordHash(ctx, revision, password, auth.record[32:40], auth.extra)
		if err != nil {
			return nil, err
		}
		if subtle.ConstantTimeCompare(hash, auth.record[:32]) != 1 {
			continue
		}
		wrapped, _ := d[auth.keyField].(content.String)
		if len(wrapped) != 32 {
			return nil, ErrEncrypted
		}
		k, err := passwordHash(ctx, revision, password, auth.record[40:48], auth.extra)
		if err != nil {
			return nil, err
		}
		block, err := aes.NewCipher(k)
		if err != nil {
			return nil, ErrEncrypted
		}
		key := make([]byte, 32)
		cipher.NewCBCDecrypter(block, make([]byte, aes.BlockSize)).CryptBlocks(key, wrapped)
		if perms, ok := d["Perms"].(content.String); ok {
			if len(perms) != aes.BlockSize {
				return nil, ErrEncrypted
			}
			block, _ := aes.NewCipher(key)
			var plain [aes.BlockSize]byte
			block.Decrypt(plain[:], perms)
			permissions, _ := content.Int(d["P"])
			if string(plain[9:12]) != "adb" || binary.LittleEndian.Uint32(plain[:]) != uint32(permissions) ||
				(plain[8] == 'T') != (d["EncryptMetadata"] != content.Bool(false)) {
				return nil, ErrEncrypted
			}
		}
		return key, nil
	}
	return nil, ErrEncrypted
}

// Algorithm 2.B, used by revision 6 for both password validation and key
// derivation. Revision 5 uses only the initial SHA-256 digest.
func passwordHash(ctx context.Context, revision int64, password, salt, extra []byte) ([]byte, error) {
	initial := sha256.Sum256(bytes.Join([][]byte{password, salt, extra}, nil))
	key := initial[:]
	if revision == 5 {
		return key, nil
	}
	var buf [64 * (127 + 64 + 48)]byte
	for round := 1; ; round++ {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		block, _ := aes.NewCipher(key[:16])
		n := copy(buf[:], password)
		n += copy(buf[n:], key)
		n += copy(buf[n:], extra)
		data := buf[:64*n]
		for i := n; i < len(data); i *= 2 {
			copy(data[i:], data[:i])
		}
		cipher.NewCBCEncrypter(block, key[16:32]).CryptBlocks(data, data)
		sum := 0
		for _, b := range data[:16] {
			sum += int(b)
		}
		switch sum % 3 {
		case 0:
			h := sha256.Sum256(data)
			key = h[:]
		case 1:
			h := sha512.Sum384(data)
			key = h[:]
		case 2:
			h := sha512.Sum512(data)
			key = h[:]
		}
		if round >= 64 && int(data[len(data)-1]) <= round-32 {
			return key[:32], nil
		}
	}
}

var padding = []byte{
	0x28, 0xbf, 0x4e, 0x5e, 0x4e, 0x75, 0x8a, 0x41, 0x64, 0x00, 0x4e, 0x56, 0xff, 0xfa, 0x01, 0x08,
	0x2e, 0x2e, 0x00, 0xb6, 0xd0, 0x68, 0x3e, 0x80, 0x2f, 0x0c, 0xa9, 0xfe, 0x64, 0x53, 0x69, 0x7a,
}

func legacyKey(d content.Dict, id []byte, revision int64, password, owner, user []byte) []byte {
	if len(owner) != 32 || len(user) < 32 {
		return nil
	}
	bits, _ := content.Int(d["Length"])
	if bits == 0 || revision == 2 {
		bits = 40
	}
	if bits < 40 || bits > 128 || bits%8 != 0 {
		return nil
	}
	n := int(bits / 8)
	p, _ := content.Int(d["P"])
	padded := make([]byte, 32)
	copy(padded[copy(padded, password):], padding)
	verify := func(input []byte) []byte {
		h := md5.New()
		h.Write(input)
		h.Write(owner)
		h.Write(binary.LittleEndian.AppendUint32(nil, uint32(p)))
		h.Write(id)
		if revision >= 4 && d["EncryptMetadata"] == content.Bool(false) {
			h.Write([]byte{255, 255, 255, 255})
		}
		k := h.Sum(nil)[:n]
		if revision >= 3 {
			for range 50 {
				digest := md5.Sum(k)
				k = digest[:n]
			}
		}
		check := bytes.Clone(padding)
		if revision == 2 {
			rc4Block(k, check, 0)
		} else {
			digest := md5.Sum(append(check, id...))
			check = digest[:]
			for i := range 20 {
				rc4Block(k, check, byte(i))
			}
		}
		if subtle.ConstantTimeCompare(check, user[:len(check)]) == 1 {
			return k
		}
		return nil
	}
	if key := verify(padded); key != nil {
		return key
	}
	// The owner validation path (algorithm 7) uses the same final check.
	digest := md5.Sum(padded)
	value := bytes.Clone(owner)
	if revision >= 3 {
		for range 50 {
			digest = md5.Sum(digest[:])
		}
		for i := 19; i >= 0; i-- {
			rc4Block(digest[:n], value, byte(i))
		}
	} else {
		rc4Block(digest[:n], value, 0)
	}
	return verify(value)
}

func rc4Block(key, data []byte, round byte) {
	var k [16]byte
	for i, b := range key {
		k[i] = b ^ round
	}
	c, _ := rc4.NewCipher(k[:len(key)])
	c.XORKeyStream(data, data)
}

func (s *security) stream(stream *content.Stream, filters content.Array, params content.Object) ([]byte, error) {
	method := s.streamMethod
	if stream.Dict["Type"] == content.Name("Metadata") && !s.encryptMetadata {
		return stream.Raw, nil
	}
	if len(filters) > 0 && filters[0] == content.Name("Crypt") {
		if a, ok := params.(content.Array); ok && len(a) > 0 {
			params = a[0]
		}
		d, _ := params.(content.Dict)
		method = s.method(d["Name"])
	}
	return s.decrypt(stream.Ref, method, stream.Raw)
}

func (s *security) strings(ref content.Ref, o content.Object) (content.Object, error) {
	switch v := o.(type) {
	case content.String:
		data, err := s.decrypt(ref, s.stringsMethod, v)
		return content.String(data), err
	case content.Dict:
		for key, item := range v {
			// ISO 32000-2 §7.6.1 excludes the signature value from string
			// encryption, even when a signature is inline in the catalog.
			if key == "Contents" && (v["Type"] == content.Name("Sig") || v["Type"] == content.Name("DocTimeStamp")) {
				continue
			}
			next, err := s.strings(ref, item)
			if err != nil {
				return nil, err
			}
			v[key] = next
		}
	case content.Array:
		for i, item := range v {
			next, err := s.strings(ref, item)
			if err != nil {
				return nil, err
			}
			v[i] = next
		}
	case *content.Stream:
		if _, err := s.strings(ref, v.Dict); err != nil {
			return nil, err
		}
	}
	return o, nil
}

func (s *security) decrypt(ref content.Ref, method content.Name, data []byte) ([]byte, error) {
	if method == "None" || len(data) == 0 {
		return data, nil
	}
	key := s.key
	switch method {
	case "V2", "AESV2":
		buf := bytes.Clone(key)
		buf = append(buf, byte(ref.ID), byte(ref.ID>>8), byte(ref.ID>>16), byte(ref.Generation), byte(ref.Generation>>8))
		if method == "AESV2" {
			buf = append(buf, "sAlT"...)
		}
		digest := md5.Sum(buf)
		key = digest[:min(16, len(key)+5)]
		if method == "V2" {
			out := bytes.Clone(data)
			rc4Block(key, out, 0)
			return out, nil
		}
	case "AESV3":
		if len(key) != 32 {
			return nil, ErrEncrypted
		}
	default:
		return nil, ErrEncrypted
	}
	block, err := aes.NewCipher(key)
	if err != nil || len(data) < 2*aes.BlockSize || len(data)%aes.BlockSize != 0 {
		return nil, ErrEncrypted
	}
	out := make([]byte, len(data)-aes.BlockSize)
	cipher.NewCBCDecrypter(block, data[:aes.BlockSize]).CryptBlocks(out, data[aes.BlockSize:])
	n := int(out[len(out)-1])
	if n == 0 || n > aes.BlockSize || !bytes.Equal(out[len(out)-n:], bytes.Repeat([]byte{byte(n)}, n)) {
		return nil, ErrEncrypted
	}
	return out[:len(out)-n], nil
}
