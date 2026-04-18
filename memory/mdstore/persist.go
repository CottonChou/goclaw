package mdstore

import (
	"encoding/binary"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"time"
)

// catalogVersion bumps whenever the on-disk format of catalog.json changes.
const catalogVersion = 1

// catalogEntry is the persisted form of one chunk. Vectors are NOT stored
// here; they live in embeddings.bin and are referenced by VectorOffset.
type catalogEntry struct {
	ID            string    `json:"id"`
	Text          string    `json:"text"`
	Source        string    `json:"source"`
	Type          string    `json:"type"`
	FilePath      string    `json:"file_path"`
	RelPath       string    `json:"rel_path,omitempty"`
	HeadingPath   string    `json:"heading_path,omitempty"`
	Heading       string    `json:"heading,omitempty"`
	StartLine     int       `json:"start_line"`
	EndLine       int       `json:"end_line"`
	ChunkIdx      int       `json:"chunk_idx"`
	Hash          string    `json:"hash"`
	CreatedAt     time.Time `json:"created_at"`
	UpdatedAt     time.Time `json:"updated_at"`
	Tags          []string  `json:"tags,omitempty"`
	Importance    float64   `json:"importance,omitempty"`
	AccessCount   int       `json:"access_count,omitempty"`
	LastAccessed  time.Time `json:"last_accessed,omitempty"`
	VectorOffset  int64     `json:"vec_offset"` // byte offset in embeddings.bin
	VectorPresent bool      `json:"vec_present"`
}

// catalogFile is the root of catalog.json.
type catalogFile struct {
	Version   int                      `json:"version"`
	Dimension int                      `json:"dimension"`
	Files     map[string]fileMetadata  `json:"files"`   // rel/abs path -> metadata
	Entries   map[string]*catalogEntry `json:"entries"` // chunk ID -> entry
}

// fileMetadata tracks per-file state for incremental indexing.
type fileMetadata struct {
	AbsPath  string    `json:"abs_path"`
	ModTime  time.Time `json:"mod_time"`
	Size     int64     `json:"size"`
	Hash     string    `json:"hash"`     // sha256 of file content
	ChunkIDs []string  `json:"chunk_ids"`
}

// loadCatalog reads catalog.json from indexDir; returns an empty catalog
// if the file doesn't exist.
func loadCatalog(indexDir string) (*catalogFile, error) {
	path := filepath.Join(indexDir, "catalog.json")
	data, err := os.ReadFile(path)
	if err != nil {
		if os.IsNotExist(err) {
			return &catalogFile{
				Version: catalogVersion,
				Files:   make(map[string]fileMetadata),
				Entries: make(map[string]*catalogEntry),
			}, nil
		}
		return nil, fmt.Errorf("read catalog: %w", err)
	}
	var cat catalogFile
	if err := json.Unmarshal(data, &cat); err != nil {
		return nil, fmt.Errorf("parse catalog: %w", err)
	}
	if cat.Files == nil {
		cat.Files = make(map[string]fileMetadata)
	}
	if cat.Entries == nil {
		cat.Entries = make(map[string]*catalogEntry)
	}
	return &cat, nil
}

// saveCatalog writes catalog.json atomically (write to .tmp then rename).
func saveCatalog(indexDir string, cat *catalogFile) error {
	if err := os.MkdirAll(indexDir, 0o755); err != nil {
		return err
	}
	cat.Version = catalogVersion
	data, err := json.MarshalIndent(cat, "", "  ")
	if err != nil {
		return err
	}
	tmp := filepath.Join(indexDir, "catalog.json.tmp")
	if err := os.WriteFile(tmp, data, 0o644); err != nil {
		return err
	}
	return os.Rename(tmp, filepath.Join(indexDir, "catalog.json"))
}

// embeddingsFile manages a packed binary file of float32 vectors.
//
// Layout (all little-endian):
//
//	[uint32 magic = 0x4D444256 ("MDBV")][uint32 version=1][uint32 dimension]
//	then a stream of records:
//	  [uint32 dim][dim * float32 weights]
//
// VectorOffset in the catalog is the byte offset of the [uint32 dim] header
// for that record.
type embeddingsFile struct {
	path      string
	dimension int
}

const (
	embMagic   uint32 = 0x4D444256
	embVersion uint32 = 1
	embHeader         = 12 // 3 * uint32
)

// openEmbeddings prepares an embeddings file. If it doesn't exist, create
// it with the given dimension. If it exists, validate the dimension.
func openEmbeddings(path string, dim int) (*embeddingsFile, error) {
	if dim <= 0 {
		return nil, fmt.Errorf("invalid dimension %d", dim)
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return nil, err
	}
	if _, err := os.Stat(path); os.IsNotExist(err) {
		f, err := os.Create(path)
		if err != nil {
			return nil, err
		}
		defer f.Close()
		if err := binary.Write(f, binary.LittleEndian, embMagic); err != nil {
			return nil, err
		}
		if err := binary.Write(f, binary.LittleEndian, embVersion); err != nil {
			return nil, err
		}
		if err := binary.Write(f, binary.LittleEndian, uint32(dim)); err != nil {
			return nil, err
		}
		return &embeddingsFile{path: path, dimension: dim}, nil
	}
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	var magic, version, fileDim uint32
	if err := binary.Read(f, binary.LittleEndian, &magic); err != nil {
		return nil, err
	}
	if err := binary.Read(f, binary.LittleEndian, &version); err != nil {
		return nil, err
	}
	if err := binary.Read(f, binary.LittleEndian, &fileDim); err != nil {
		return nil, err
	}
	if magic != embMagic {
		return nil, fmt.Errorf("embeddings.bin: bad magic 0x%x", magic)
	}
	if version != embVersion {
		return nil, fmt.Errorf("embeddings.bin: unsupported version %d", version)
	}
	if int(fileDim) != dim {
		return nil, fmt.Errorf("embeddings.bin dimension %d != provider dimension %d", fileDim, dim)
	}
	return &embeddingsFile{path: path, dimension: dim}, nil
}

// Append writes vec to the end of the file and returns its byte offset.
func (e *embeddingsFile) Append(vec []float32) (int64, error) {
	if len(vec) != e.dimension {
		return 0, fmt.Errorf("vector dim %d != %d", len(vec), e.dimension)
	}
	f, err := os.OpenFile(e.path, os.O_RDWR|os.O_APPEND, 0o644)
	if err != nil {
		return 0, err
	}
	defer f.Close()
	off, err := f.Seek(0, io.SeekEnd)
	if err != nil {
		return 0, err
	}
	if err := binary.Write(f, binary.LittleEndian, uint32(e.dimension)); err != nil {
		return 0, err
	}
	if err := binary.Write(f, binary.LittleEndian, vec); err != nil {
		return 0, err
	}
	return off, nil
}

// Read returns the vector stored at offset off. The file is opened
// per-call; for bulk reads use ReadAll.
func (e *embeddingsFile) Read(off int64) ([]float32, error) {
	f, err := os.Open(e.path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	if _, err := f.Seek(off, io.SeekStart); err != nil {
		return nil, err
	}
	var dim uint32
	if err := binary.Read(f, binary.LittleEndian, &dim); err != nil {
		return nil, err
	}
	if int(dim) != e.dimension {
		return nil, fmt.Errorf("vec at %d has dim %d, expected %d", off, dim, e.dimension)
	}
	vec := make([]float32, dim)
	if err := binary.Read(f, binary.LittleEndian, vec); err != nil {
		return nil, err
	}
	return vec, nil
}

// ReadAll loads every vector referenced by entries into memory.
// Returns id -> vec.
func (e *embeddingsFile) ReadAll(entries map[string]*catalogEntry) (map[string][]float32, error) {
	out := make(map[string][]float32, len(entries))
	f, err := os.Open(e.path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	for id, entry := range entries {
		if !entry.VectorPresent {
			continue
		}
		if _, err := f.Seek(entry.VectorOffset, io.SeekStart); err != nil {
			return nil, err
		}
		var dim uint32
		if err := binary.Read(f, binary.LittleEndian, &dim); err != nil {
			return nil, err
		}
		if int(dim) != e.dimension {
			return nil, fmt.Errorf("vec %s has dim %d, expected %d", id, dim, e.dimension)
		}
		vec := make([]float32, dim)
		if err := binary.Read(f, binary.LittleEndian, vec); err != nil {
			return nil, err
		}
		out[id] = vec
	}
	return out, nil
}
