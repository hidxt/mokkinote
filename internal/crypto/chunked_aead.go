package crypto

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"strconv"
)

const (
	ChunkMagic         = "MOKKIENC"
	ChunkHeaderSize    = 32
	ChunkFormatVersion = uint16(1)
	DefaultChunkSize   = uint32(65536) // 64 KiB
	GCMTagSize         = 16
	NoncePrefixSize    = 8
	ChunkAADPrefix     = "mokkinote:att:v1|"
	AttKeyDerivePrefix = "mokkinote:att-key:v1|"
)

var (
	ErrInvalidChunkHeader = errors.New("invalid MOKKIENC header")
	ErrChunkAuthFailed    = errors.New("chunk AEAD authentication failed")
	ErrInvalidByteRange   = errors.New("invalid byte range")
)

// ChunkMeta binds encrypted attachment chunks to a specific attachment, owner, and key version.
type ChunkMeta struct {
	AttachmentID string
	OwnerID      string
	KeyVersion   uint32
	NoncePrefix  [NoncePrefixSize]byte
	ChunkSize    uint32
}

// NewChunkMeta creates fresh chunk encryption metadata with a random 8-byte NoncePrefix.
func NewChunkMeta(attachmentID, ownerID string, keyVersion uint32) (ChunkMeta, error) {
	var prefix [NoncePrefixSize]byte
	if _, err := rand.Read(prefix[:]); err != nil {
		return ChunkMeta{}, fmt.Errorf("generate nonce prefix: %w", err)
	}
	return ChunkMeta{
		AttachmentID: attachmentID,
		OwnerID:      ownerID,
		KeyVersion:   keyVersion,
		NoncePrefix:  prefix,
		ChunkSize:    DefaultChunkSize,
	}, nil
}

// EncodeHeader encodes the fixed 32-byte MOKKIENC binary header (Big-Endian).
func EncodeHeader(meta ChunkMeta) [ChunkHeaderSize]byte {
	var hdr [ChunkHeaderSize]byte
	copy(hdr[0:8], ChunkMagic)
	binary.BigEndian.PutUint16(hdr[8:10], ChunkFormatVersion)
	binary.BigEndian.PutUint16(hdr[10:12], 0) // Flags
	chunkSize := meta.ChunkSize
	if chunkSize == 0 {
		chunkSize = DefaultChunkSize
	}
	binary.BigEndian.PutUint32(hdr[12:16], chunkSize)
	binary.BigEndian.PutUint32(hdr[16:20], meta.KeyVersion)
	copy(hdr[20:28], meta.NoncePrefix[:])
	// hdr[28:32] Reserved = 0x00000000
	return hdr
}

// DecodeHeader parses and validates the 32-byte MOKKIENC binary header.
func DecodeHeader(raw []byte) (ChunkMeta, error) {
	if len(raw) != ChunkHeaderSize {
		return ChunkMeta{}, ErrInvalidChunkHeader
	}
	if string(raw[0:8]) != ChunkMagic {
		return ChunkMeta{}, ErrInvalidChunkHeader
	}
	ver := binary.BigEndian.Uint16(raw[8:10])
	flags := binary.BigEndian.Uint16(raw[10:12])
	chunkSize := binary.BigEndian.Uint32(raw[12:16])
	keyVer := binary.BigEndian.Uint32(raw[16:20])
	reserved := binary.BigEndian.Uint32(raw[28:32])
	if ver != ChunkFormatVersion || flags != 0 || chunkSize == 0 || reserved != 0 {
		return ChunkMeta{}, ErrInvalidChunkHeader
	}
	var prefix [NoncePrefixSize]byte
	copy(prefix[:], raw[20:28])
	return ChunkMeta{
		KeyVersion:  keyVer,
		NoncePrefix: prefix,
		ChunkSize:   chunkSize,
	}, nil
}

func deriveAttachmentGCM(kekAttach [32]byte, meta ChunkMeta) (cipher.AEAD, error) {
	dek, err := DeriveSubkey(kekAttach[:], meta.NoncePrefix[:], AttKeyDerivePrefix+meta.AttachmentID)
	if err != nil {
		return nil, err
	}
	defer clear(dek[:])

	block, err := aes.NewCipher(dek[:])
	if err != nil {
		return nil, err
	}
	return cipher.NewGCM(block)
}

func chunkNonce(prefix [NoncePrefixSize]byte, index uint32) [12]byte {
	var nonce [12]byte
	copy(nonce[0:8], prefix[:])
	binary.BigEndian.PutUint32(nonce[8:12], index)
	return nonce
}

func chunkAAD(meta ChunkMeta, index uint32, isFinal bool) []byte {
	finalFlag := "0"
	if isFinal {
		finalFlag = "1"
	}
	return []byte(ChunkAADPrefix + meta.AttachmentID + "|" + meta.OwnerID + "|" +
		strconv.FormatUint(uint64(meta.KeyVersion), 10) + "|" +
		strconv.FormatUint(uint64(index), 10) + "|" + finalFlag)
}

// ExpectedEncryptedSize returns the exact encrypted file size for a given plaintext size.
func ExpectedEncryptedSize(plainSize int64, chunkSize uint32) int64 {
	if chunkSize == 0 {
		chunkSize = DefaultChunkSize
	}
	if plainSize == 0 {
		return ChunkHeaderSize + GCMTagSize
	}
	cs := int64(chunkSize)
	chunks := (plainSize + cs - 1) / cs
	return ChunkHeaderSize + plainSize + chunks*GCMTagSize
}

// EncryptStream encrypts src into dst using 64 KiB Chunked AES-256-GCM (S10).
// Returns plaintext byte count, encrypted byte count, and plaintext SHA-256 hex.
func EncryptStream(dst io.Writer, src io.Reader, meta ChunkMeta, kekAttach [32]byte) (plainSize int64, encSize int64, plainSHA256 string, err error) {
	if meta.AttachmentID == "" || meta.OwnerID == "" {
		return 0, 0, "", errors.New("attachmentID and ownerID are required")
	}
	if meta.ChunkSize == 0 {
		meta.ChunkSize = DefaultChunkSize
	}
	gcm, err := deriveAttachmentGCM(kekAttach, meta)
	if err != nil {
		return 0, 0, "", err
	}

	hdr := EncodeHeader(meta)
	if _, err := dst.Write(hdr[:]); err != nil {
		return 0, 0, "", err
	}
	encSize = ChunkHeaderSize

	hasher := sha256.New()
	buf := make([]byte, meta.ChunkSize)
	var chunkIdx uint32

	// Read with 1-byte lookahead via double-buffering so we always know exact isFinal.
	curr, err := readFullChunk(src, buf)
	if err != nil {
		return 0, 0, "", err
	}
	if len(curr) == 0 {
		// Empty file: emit one 0-byte final chunk with 16B GCM tag.
		nonce := chunkNonce(meta.NoncePrefix, 0)
		ct := gcm.Seal(nil, nonce[:], nil, chunkAAD(meta, 0, true))
		if _, err := dst.Write(ct); err != nil {
			return 0, 0, "", err
		}
		encSize += int64(len(ct))
		return 0, encSize, hex.EncodeToString(hasher.Sum(nil)), nil
	}

	nextBuf := make([]byte, meta.ChunkSize)
	for {
		next, readErr := readFullChunk(src, nextBuf)
		if readErr != nil {
			return 0, 0, "", readErr
		}
		isFinal := len(next) == 0
		hasher.Write(curr)
		plainSize += int64(len(curr))

		nonce := chunkNonce(meta.NoncePrefix, chunkIdx)
		ct := gcm.Seal(nil, nonce[:], curr, chunkAAD(meta, chunkIdx, isFinal))
		if _, err := dst.Write(ct); err != nil {
			return 0, 0, "", err
		}
		encSize += int64(len(ct))

		if isFinal {
			break
		}
		chunkIdx++
		buf, nextBuf = nextBuf, buf
		curr = next
	}

	return plainSize, encSize, hex.EncodeToString(hasher.Sum(nil)), nil
}

// DecryptStream decrypts an entire MOKKIENC stream, validating header, all chunk tags,
// final-chunk marker, and returns plaintext SHA-256 hex.
func DecryptStream(dst io.Writer, src io.Reader, expectedMeta ChunkMeta, plainSize int64, kekAttach [32]byte) (string, error) {
	var hdrBuf [ChunkHeaderSize]byte
	if _, err := io.ReadFull(src, hdrBuf[:]); err != nil {
		return "", ErrInvalidChunkHeader
	}
	hdrMeta, err := DecodeHeader(hdrBuf[:])
	if err != nil {
		return "", err
	}
	if hdrMeta.KeyVersion != expectedMeta.KeyVersion || hdrMeta.NoncePrefix != expectedMeta.NoncePrefix {
		return "", ErrChunkAuthFailed
	}
	meta := expectedMeta
	meta.ChunkSize = hdrMeta.ChunkSize

	gcm, err := deriveAttachmentGCM(kekAttach, meta)
	if err != nil {
		return "", err
	}

	hasher := sha256.New()
	if plainSize == 0 {
		var tag [GCMTagSize]byte
		if _, err := io.ReadFull(src, tag[:]); err != nil {
			return "", ErrChunkAuthFailed
		}
		nonce := chunkNonce(meta.NoncePrefix, 0)
		if _, err := gcm.Open(nil, nonce[:], tag[:], chunkAAD(meta, 0, true)); err != nil {
			return "", ErrChunkAuthFailed
		}
		// Ensure no trailing garbage bytes after final chunk.
		var extra [1]byte
		if n, _ := src.Read(extra[:]); n > 0 {
			return "", ErrChunkAuthFailed
		}
		return hex.EncodeToString(hasher.Sum(nil)), nil
	}

	cs := int64(meta.ChunkSize)
	totalChunks := uint32((plainSize + cs - 1) / cs)
	ctBuf := make([]byte, int(meta.ChunkSize)+GCMTagSize)

	var remaining = plainSize
	for i := uint32(0); i < totalChunks; i++ {
		chunkPlainLen := cs
		if remaining < chunkPlainLen {
			chunkPlainLen = remaining
		}
		isFinal := i == totalChunks-1
		ctLen := int(chunkPlainLen) + GCMTagSize
		if _, err := io.ReadFull(src, ctBuf[:ctLen]); err != nil {
			return "", ErrChunkAuthFailed
		}
		nonce := chunkNonce(meta.NoncePrefix, i)
		plain, err := gcm.Open(nil, nonce[:], ctBuf[:ctLen], chunkAAD(meta, i, isFinal))
		if err != nil {
			return "", ErrChunkAuthFailed
		}
		hasher.Write(plain)
		if dst != nil {
			if _, err := dst.Write(plain); err != nil {
				return "", err
			}
		}
		remaining -= chunkPlainLen
	}

	var extra [1]byte
	if n, _ := src.Read(extra[:]); n > 0 {
		return "", ErrChunkAuthFailed
	}
	return hex.EncodeToString(hasher.Sum(nil)), nil
}

// DecryptRange performs O(1)-seek, O(64 KiB)-memory decryption for HTTP 206 Range [start, end] inclusive.
func DecryptRange(dst io.Writer, src io.ReadSeeker, expectedMeta ChunkMeta, plainSize, start, end int64, kekAttach [32]byte) error {
	if plainSize < 0 || start < 0 || end < start || (plainSize > 0 && end >= plainSize) {
		return ErrInvalidByteRange
	}
	if _, err := src.Seek(0, io.SeekStart); err != nil {
		return err
	}
	var hdrBuf [ChunkHeaderSize]byte
	if _, err := io.ReadFull(src, hdrBuf[:]); err != nil {
		return ErrInvalidChunkHeader
	}
	hdrMeta, err := DecodeHeader(hdrBuf[:])
	if err != nil {
		return err
	}
	if hdrMeta.KeyVersion != expectedMeta.KeyVersion || hdrMeta.NoncePrefix != expectedMeta.NoncePrefix {
		return ErrChunkAuthFailed
	}
	meta := expectedMeta
	meta.ChunkSize = hdrMeta.ChunkSize

	gcm, err := deriveAttachmentGCM(kekAttach, meta)
	if err != nil {
		return err
	}

	if plainSize == 0 {
		// Authenticate empty file tag even if zero bytes requested.
		var tag [GCMTagSize]byte
		if _, err := io.ReadFull(src, tag[:]); err != nil {
			return ErrChunkAuthFailed
		}
		nonce := chunkNonce(meta.NoncePrefix, 0)
		if _, err := gcm.Open(nil, nonce[:], tag[:], chunkAAD(meta, 0, true)); err != nil {
			return ErrChunkAuthFailed
		}
		return nil
	}

	cs := int64(meta.ChunkSize)
	totalChunks := uint32((plainSize + cs - 1) / cs)
	firstChunk := uint32(start / cs)
	lastChunk := uint32(end / cs)

	encOffset := int64(ChunkHeaderSize) + int64(firstChunk)*(cs+GCMTagSize)
	if _, err := src.Seek(encOffset, io.SeekStart); err != nil {
		return err
	}

	ctBuf := make([]byte, int(meta.ChunkSize)+GCMTagSize)
	for i := firstChunk; i <= lastChunk; i++ {
		chunkStart := int64(i) * cs
		chunkPlainLen := cs
		if plainSize-chunkStart < chunkPlainLen {
			chunkPlainLen = plainSize - chunkStart
		}
		isFinal := i == totalChunks-1
		ctLen := int(chunkPlainLen) + GCMTagSize
		if _, err := io.ReadFull(src, ctBuf[:ctLen]); err != nil {
			return ErrChunkAuthFailed
		}
		nonce := chunkNonce(meta.NoncePrefix, i)
		plain, err := gcm.Open(nil, nonce[:], ctBuf[:ctLen], chunkAAD(meta, i, isFinal))
		if err != nil {
			return ErrChunkAuthFailed
		}

		sliceStart := int64(0)
		if i == firstChunk {
			sliceStart = start - chunkStart
		}
		sliceEnd := chunkPlainLen
		if i == lastChunk {
			sliceEnd = (end - chunkStart) + 1
		}
		if _, err := dst.Write(plain[sliceStart:sliceEnd]); err != nil {
			return err
		}
	}
	return nil
}

func readFullChunk(r io.Reader, buf []byte) ([]byte, error) {
	n, err := io.ReadFull(r, buf)
	if err == nil {
		return buf[:n], nil
	}
	if errors.Is(err, io.EOF) {
		return nil, nil
	}
	if errors.Is(err, io.ErrUnexpectedEOF) {
		return buf[:n], nil
	}
	return nil, err
}
