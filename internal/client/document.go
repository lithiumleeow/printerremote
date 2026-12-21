package client

import (
	"bytes"
	"crypto/aes"
	"crypto/cipher"
	"crypto/pbkdf2"
	"crypto/rand"
	"crypto/sha256"
	"encoding/binary"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"time"

	"printbridge/internal/protocol"
)

const maxPDF = 25 << 20

// Envelope: 16-byte salt, Unix seconds, random nonce, ciphertext and GCM tag.
// Bind every immutable routing field, including copy count, to the document.
func envelope(secret string, j protocol.Job, header []byte) (cipher.AEAD, []byte, error) {
	key, err := pbkdf2.Key(sha256.New, secret, header[:16], 600000, 32)
	if err != nil {
		return nil, nil, err
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, nil, err
	}
	gcm, err := cipher.NewGCMWithRandomNonce(block)
	aad, _ := json.Marshal([]any{"printbridge-1", j.ID, j.DeviceID, j.Printer, j.Title, j.Sender, j.Copies, header})
	return gcm, aad, err
}

func seal(secret string, j protocol.Job, pdf []byte) ([]byte, error) {
	header := make([]byte, 24)
	rand.Read(header[:16])
	binary.BigEndian.PutUint64(header[16:], uint64(time.Now().Unix()))
	gcm, aad, err := envelope(secret, j, header)
	if err != nil {
		return nil, err
	}
	return gcm.Seal(header, nil, pdf, aad), nil
}

func unseal(secret string, s protocol.Submission) ([]byte, error) {
	if len(s.Data) < 52 || len(s.Data) > maxPDF+52 || !idFormat.MatchString(s.ID) || s.Copies < 1 || s.Copies > 99 {
		return nil, errors.New("无效打印任务")
	}
	age := time.Since(time.Unix(int64(binary.BigEndian.Uint64(s.Data[16:24])), 0))
	if age > 26*time.Hour || age < -time.Hour {
		return nil, errors.New("任务已过期，请检查两端系统时间")
	}
	gcm, aad, err := envelope(secret, s.Job, s.Data[:24])
	if err != nil {
		return nil, err
	}
	pdf, err := gcm.Open(nil, nil, s.Data[24:], aad)
	if err != nil {
		return nil, errors.New("文件验证失败，请检查两端文件密钥是否一致")
	}
	if !bytes.HasPrefix(pdf, []byte("%PDF-")) {
		return nil, errors.New("无效 PDF")
	}
	return pdf, nil
}

// Reserve before calling the OS. Losing a receipt must never trigger a
// second spool attempt, even after a crash or a relay backup restoration.
func reserve(dir, id string) error {
	path := filepath.Join(dir, "received")
	if err := os.MkdirAll(path, 0700); err != nil {
		return err
	}
	entries, err := os.ReadDir(path)
	if err != nil {
		return err
	}
	for _, e := range entries {
		if idFormat.MatchString(e.Name()) {
			if stat, err := e.Info(); err == nil && time.Since(stat.ModTime()) > 30*time.Hour {
				os.Remove(filepath.Join(path, e.Name()))
			}
		}
	}
	f, err := os.OpenFile(filepath.Join(path, id), os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if os.IsExist(err) {
		return errors.New("已处理过此任务，请核对系统打印队列")
	}
	if err != nil {
		return err
	}
	return f.Close()
}
