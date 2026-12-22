package gcode

import (
	"compress/gzip"
	"crypto/md5"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"git.kuhree.com/kuhree.com/carbonctl/upload"
)

const (
	contentSuffix = ".gz"
	factsSuffix   = ".json"
	partialPrefix = "partial-"
	idBytes       = 16
	// factsMaximumBytes is the largest facts file that is read.
	factsMaximumBytes = 1 << 16
)

// errWrongSize says the content is not the size the listing gave.
var errWrongSize = errors.New("gcode: the file is not the size the printer lists")

// Store is the kept copies in one directory: for each, the content gzipped
// and its facts in a JSON file beside it. Both are written under a temporary
// name and renamed, the facts last, so a crash leaves no half copy. What is
// damaged or not the store's own is skipped.
type Store struct {
	directory string
	mutex     sync.Mutex
}

// OpenStore makes the directory, clears what a crash left and drops the
// copies over their limits.
func OpenStore(directory string, now time.Time) (*Store, error) {
	if err := os.MkdirAll(directory, 0o700); err != nil {
		return nil, err
	}
	store := &Store{directory: directory}
	entries, err := os.ReadDir(directory)
	if err != nil {
		return nil, err
	}
	for _, entry := range entries {
		name := entry.Name()
		id, isContent := strings.CutSuffix(name, contentSuffix)
		isOrphan := isContent && isID(id) && !exists(store.path(id, factsSuffix))
		if isOrphan || strings.HasPrefix(name, partialPrefix) {
			_ = os.Remove(filepath.Join(directory, name))
		}
	}
	return store, store.prune("", now)
}

func exists(filePath string) bool {
	_, err := os.Stat(filePath)
	return !errors.Is(err, os.ErrNotExist)
}

func isID(id string) bool {
	decoded, err := hex.DecodeString(id)
	return err == nil && len(decoded) == idBytes
}

func idOf(name, sum string) string {
	hashed := sha256.Sum256([]byte(name + "\x00" + sum))
	return hex.EncodeToString(hashed[:idBytes])
}

func (store *Store) path(id, suffix string) string {
	return filepath.Join(store.directory, id+suffix)
}

// Copies is every whole copy.
func (store *Store) Copies() ([]Copy, error) {
	store.mutex.Lock()
	defer store.mutex.Unlock()
	byID, err := store.load()
	copies := make([]Copy, 0, len(byID))
	for _, kept := range byID {
		copies = append(copies, kept)
	}
	return copies, err
}

// Size is what the copies take on disk.
func (store *Store) Size() int64 {
	copies, _ := store.Copies()
	var total int64
	for _, kept := range copies {
		total += kept.StoredBytes
	}
	return total
}

func (store *Store) load() (map[string]Copy, error) {
	entries, err := os.ReadDir(store.directory)
	if err != nil {
		return nil, err
	}
	copies := map[string]Copy{}
	for _, entry := range entries {
		id, isFacts := strings.CutSuffix(entry.Name(), factsSuffix)
		if !isFacts || !isID(id) || !entry.Type().IsRegular() {
			continue
		}
		if kept, ok := store.read(id); ok {
			copies[id] = kept
		}
	}
	return copies, nil
}

func (store *Store) read(id string) (Copy, bool) {
	file, err := os.Open(store.path(id, factsSuffix))
	if err != nil {
		return Copy{}, false
	}
	defer file.Close()
	var kept Copy
	if json.NewDecoder(io.LimitReader(file, factsMaximumBytes)).Decode(&kept) != nil || idOf(kept.Name, kept.MD5) != id {
		return Copy{}, false
	}
	content, err := os.Stat(store.path(id, contentSuffix))
	return kept, err == nil && content.Size() == kept.StoredBytes
}

// Content opens a copy's gzipped content. It stays readable if the copy is
// dropped while it is open.
func (store *Store) Content(kept Copy) (*os.File, error) {
	return os.Open(store.path(idOf(kept.Name, kept.MD5), contentSuffix))
}

// Add keeps the content under the name. The same content under the same name
// is kept once. A wantBytes of 0 or more is the size the content must have.
func (store *Store) Add(name string, content io.Reader, wantBytes int64, since, now time.Time) (Copy, error) {
	partial, added, err := store.compress(content)
	if err != nil {
		return Copy{}, err
	}
	defer os.Remove(partial)
	if wantBytes >= 0 && added.Bytes != wantBytes {
		return Copy{}, fmt.Errorf("%w: %d bytes, not %d", errWrongSize, added.Bytes, wantBytes)
	}
	added.Name, added.Since, added.KeptAt = name, since.UTC(), now.UTC()
	id := idOf(name, added.MD5)

	store.mutex.Lock()
	defer store.mutex.Unlock()
	if old, ok := store.read(id); ok {
		added = merge(old, added)
	}
	if err := os.Rename(partial, store.path(id, contentSuffix)); err != nil {
		return Copy{}, err
	}
	if err := store.writeFacts(id, added); err != nil {
		return Copy{}, err
	}
	return added, store.drop(id, now)
}

// compress writes the content gzipped to a temporary file, without holding it
// in memory, and says what it was.
func (store *Store) compress(content io.Reader) (partial string, added Copy, err error) {
	file, err := os.CreateTemp(store.directory, partialPrefix+"*")
	if err != nil {
		return "", Copy{}, err
	}
	defer func() {
		if closeErr := file.Close(); err == nil {
			err = closeErr
		}
		if err != nil {
			_ = os.Remove(file.Name())
		}
	}()
	sum := md5.New()
	compressed := gzip.NewWriter(file)
	added.Bytes, err = io.Copy(io.MultiWriter(compressed, sum), io.LimitReader(content, upload.FileMaximumBytes+1))
	if err == nil && added.Bytes > upload.FileMaximumBytes {
		err = upload.ErrTooLarge
	}
	if err == nil {
		err = compressed.Close()
	}
	if err == nil {
		err = file.Sync()
	}
	if err != nil {
		return "", Copy{}, err
	}
	information, err := file.Stat()
	if err != nil {
		return "", Copy{}, err
	}
	added.StoredBytes, added.MD5 = information.Size(), hex.EncodeToString(sum.Sum(nil))
	return file.Name(), added, nil
}

func (store *Store) writeFacts(id string, kept Copy) error {
	encoded, err := json.Marshal(kept)
	if err != nil {
		return err
	}
	file, err := os.CreateTemp(store.directory, partialPrefix+"*")
	if err != nil {
		return err
	}
	defer os.Remove(file.Name())
	_, err = file.Write(encoded)
	if err = errors.Join(err, file.Sync(), file.Close()); err != nil {
		return err
	}
	return os.Rename(file.Name(), store.path(id, factsSuffix))
}

func (store *Store) prune(justAdded string, now time.Time) error {
	store.mutex.Lock()
	defer store.mutex.Unlock()
	return store.drop(justAdded, now)
}

// drop removes what Drop names. The caller holds the mutex.
func (store *Store) drop(justAdded string, now time.Time) error {
	copies, err := store.load()
	if err != nil {
		return err
	}
	for _, id := range Drop(copies, justAdded, now) {
		if err := errors.Join(os.Remove(store.path(id, factsSuffix)), os.Remove(store.path(id, contentSuffix))); err != nil {
			return err
		}
	}
	return nil
}
