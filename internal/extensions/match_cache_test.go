package extensions

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/xeipuuv/gojsonschema"
)

func testSchemaCacheKey(t *testing.T, schema map[string]any) string {
	t.Helper()
	raw, err := json.Marshal(schema)
	require.NoError(t, err)
	hash := sha256.Sum256(raw)
	return hex.EncodeToString(hash[:])
}

/*
Scenario: Bounding the compiled-schema cache
Given a fixed-capacity schema cache
When more distinct schemas are inserted than the capacity
Then the oldest entries are evicted while the newest remain retrievable

Related spec scenarios: RS.EXT.2
*/
func TestSchemaCacheEvictsOldestAtCapacity(t *testing.T) {
	orig := schemaCache
	schemaCache = &schemaCacheStore{store: make(map[string]*gojsonschema.Schema)}
	defer func() { schemaCache = orig }()

	evictCount := 5
	total := schemaCacheCapacity + evictCount
	schemaFor := func(i int) map[string]any {
		return map[string]any{"type": "string", "title": fmt.Sprintf("schema-%d", i)}
	}

	keys := make([]string, total)
	var newest *gojsonschema.Schema
	for i := range total {
		schema := schemaFor(i)
		keys[i] = testSchemaCacheKey(t, schema)
		compiled, err := getCachedSchema(schema)
		require.NoError(t, err)
		if i == total-1 {
			newest = compiled
		}
	}

	schemaCache.mu.Lock()
	storeLen := len(schemaCache.store)
	orderLen := len(schemaCache.order)
	schemaCache.mu.Unlock()
	require.Equal(t, schemaCacheCapacity, storeLen)
	require.Equal(t, schemaCacheCapacity, orderLen)

	for i := range evictCount {
		assert.Nil(t, schemaCache.get(keys[i]), "oldest schema %d should be evicted", i)
	}
	for i := evictCount; i < total; i++ {
		assert.NotNil(t, schemaCache.get(keys[i]), "schema %d should be retained", i)
	}

	cachedNewest, err := getCachedSchema(schemaFor(total - 1))
	require.NoError(t, err)
	assert.Same(t, newest, cachedNewest, "newest schema should be served from cache")

	_, err = getCachedSchema(schemaFor(0))
	require.NoError(t, err)
	assert.NotNil(t, schemaCache.get(keys[0]), "requested evicted schema should be recompiled and cached")
	assert.Nil(t, schemaCache.get(keys[evictCount]), "inserting the recompiled schema should evict the oldest retained schema")
	assert.NotNil(t, schemaCache.get(keys[evictCount+1]), "schema evicted next should remain retained")
	assert.Nil(t, schemaCache.get(keys[1]), "previously evicted schema must stay evicted")
	assert.NotNil(t, schemaCache.get(keys[total-1]), "newest schema should remain retained")
	schemaCache.mu.Lock()
	assert.Len(t, schemaCache.store, schemaCacheCapacity)
	assert.Len(t, schemaCache.order, schemaCacheCapacity)
	schemaCache.mu.Unlock()
}
