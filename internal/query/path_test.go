package query

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestPath_DirectLink(t *testing.T) {
	db := indexed(t)

	// Alpha links directly to Beta via [[Beta]] in the "Vision" section.
	res, err := Path(db, "Projects/Alpha.md", "Projects/Beta.md", 6)
	require.NoError(t, err)
	assert.True(t, res.Found)
	assert.Equal(t, 1, res.Length)
	require.Len(t, res.Steps, 1)
	assert.Equal(t, "Projects/Alpha.md", res.Steps[0].FromPath)
	assert.Equal(t, "Projects/Beta.md", res.Steps[0].ToPath)
}

func TestPath_ReverseDirection(t *testing.T) {
	db := indexed(t)

	// Beta→Alpha exists directly (embed + section_links_to). Path from Alpha
	// to Beta should succeed via the direct Alpha→Beta edge, not the reverse.
	// More interestingly: path from Daily/2026-04-22 → Beta works only via
	// Alpha as a 2-hop transitive.
	res, err := Path(db, "Daily/2026-04-22.md", "Projects/Beta.md", 6)
	require.NoError(t, err)
	assert.True(t, res.Found)
	// Daily → Alpha (direct) → Beta (direct) = 2 hops.
	assert.Equal(t, 2, res.Length)
}

func TestPath_NoRoute(t *testing.T) {
	db := indexed(t)

	// orphan.md has no edges in/out, so no path reaches anywhere.
	res, err := Path(db, "orphan.md", "Projects/Alpha.md", 6)
	require.NoError(t, err)
	assert.False(t, res.Found)
	assert.Empty(t, res.Steps)
}

func TestPath_SelfIsZeroLength(t *testing.T) {
	db := indexed(t)
	res, err := Path(db, "Projects/Alpha.md", "Projects/Alpha.md", 6)
	require.NoError(t, err)
	assert.True(t, res.Found)
	assert.Equal(t, 0, res.Length)
}

func TestPath_RespectsMaxDepth(t *testing.T) {
	db := indexed(t)

	// Daily→Beta needs 2 hops. maxDepth=1 should return not-found.
	res, err := Path(db, "Daily/2026-04-22.md", "Projects/Beta.md", 1)
	require.NoError(t, err)
	assert.False(t, res.Found)
}
