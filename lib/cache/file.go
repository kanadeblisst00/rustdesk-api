package cache

import (
	"crypto/md5"
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"time"
)

type FileCache struct {
	Dir string
}

// Bound synchronization memory independently of the number of cache keys.
// Instances sharing a directory also share locks for the same file.
var fileCacheLocks [256]sync.Mutex

func (fc *FileCache) getLock(key string) *sync.Mutex {
	if absolute, err := filepath.Abs(key); err == nil {
		key = absolute
	}
	hash := md5.Sum([]byte(key))
	return &fileCacheLocks[hash[0]]
}

func (c *FileCache) Get(key string, value interface{}) error {
	data, err := c.getValue(key)
	if err != nil {
		return err
	}
	return DecodeValue(data, value)
}

// Read and expiry removal must use the same lock as replacement writes.
func (c *FileCache) getValue(key string) (string, error) {
	f := c.fileName(key)
	lock := c.getLock(f)
	lock.Lock()
	defer lock.Unlock()
	fileInfo, err := os.Stat(f)
	if err != nil {
		return "", err
	}
	difT := time.Since(fileInfo.ModTime())
	if difT >= 0 {
		if err := os.Remove(f); err != nil && !os.IsNotExist(err) {
			return "", err
		}
		return "", os.ErrNotExist
	}
	data, err := os.ReadFile(f)
	if err != nil {
		return "", err
	}
	return string(data), nil
}

// 保存值
func (c *FileCache) saveValue(key string, value string, exp int) error {
	f := c.fileName(key)
	lock := c.getLock(f)
	lock.Lock()
	defer lock.Unlock()

	// Publish only complete values with their expiry already set. A failed
	// write leaves the previous entry intact instead of truncating it.
	file, err := os.CreateTemp(filepath.Dir(f), ".rustdesk-cache-*")
	if err != nil {
		return err
	}
	temporary := file.Name()
	defer os.Remove(temporary)
	if _, err := file.Write([]byte(value)); err != nil {
		_ = file.Close()
		return err
	}
	if err := file.Close(); err != nil {
		return err
	}
	if exp <= 0 {
		exp = MaxTimeOut
	}
	expFromNow := time.Now().Add(time.Duration(exp) * time.Second)
	if err := os.Chtimes(temporary, expFromNow, expFromNow); err != nil {
		return err
	}
	return os.Rename(temporary, f)
}

func (c *FileCache) Set(key string, value interface{}, exp int) error {
	str, err := EncodeValue(value)
	if err != nil {
		return err
	}

	err = c.saveValue(key, str, exp)
	return err
}

func (c *FileCache) SetDir(path string) {
	c.Dir = path
}

func (c *FileCache) fileName(key string) string {
	f := filepath.Join(c.Dir, fmt.Sprintf("%x", md5.Sum([]byte(key))))
	return f
}

func (c *FileCache) Gc() error {
	//检查文件过期时间，并删除
	return nil
}

func NewFileCache() *FileCache {
	return &FileCache{
		Dir: os.TempDir(),
	}
}
