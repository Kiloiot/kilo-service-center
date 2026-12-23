package postgres

import (
	"testing"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/Kiloiot/kilo-service-center/KC-DB/storage"
	"github.com/Kiloiot/kilo-service-center/KC-DB/storage/models"
	"github.com/Kiloiot/kilo-service-center/pkg/clock"
	"github.com/Kiloiot/kilo-service-center/pkg/testutil"
)

const sharedSubject = "subject-shared-by-two-providers"

func externalUser(email, provider, subject string) *models.User {
	user := &models.User{ID: uuid.New(), Email: email, EmailVerified: true, IsActive: true, ExternalID: &subject}
	if provider != "" {
		user.ExternalProviderType = &provider
	}
	return user
}

func TestUserRepository_GetByExternalIdentity_MatchesProviderAndSubject(t *testing.T) {
	if testing.Short() {
		t.Skip("Skipping integration test")
	}
	db, cleanup := SetupPostgresContainer(t)
	defer cleanup()
	repo := NewUserRepository(db, clock.SystemClock{})
	ctx := testutil.TestContext()

	viaOIDC := externalUser("oidc@example.com", models.ExternalProviderOIDC, sharedSubject)
	require.NoError(t, repo.Create(ctx, viaOIDC))

	found, err := repo.GetByExternalIdentity(ctx, models.ExternalProviderOIDC, sharedSubject)
	require.NoError(t, err)
	assert.Equal(t, viaOIDC.ID, found.ID)
	_, err = repo.GetByExternalIdentity(ctx, models.ExternalProviderOAuth2, sharedSubject)
	assert.ErrorIs(t, err, storage.ErrRecordNotFound, "the same subject from another provider is another identity")

	viaOAuth2 := externalUser("oauth2@example.com", models.ExternalProviderOAuth2, sharedSubject)
	require.NoError(t, repo.Create(ctx, viaOAuth2), "another provider may assert the same subject for another account")
	found, err = repo.GetByExternalIdentity(ctx, models.ExternalProviderOAuth2, sharedSubject)
	require.NoError(t, err)
	assert.Equal(t, viaOAuth2.ID, found.ID)

	assert.Error(t, repo.Create(ctx, externalUser("again@example.com", models.ExternalProviderOIDC, sharedSubject)),
		"one account per provider and subject")
}

func TestUserRepository_KeepsTheProviderOfALinkAcrossReadsAndUpdates(t *testing.T) {
	if testing.Short() {
		t.Skip("Skipping integration test")
	}
	db, cleanup := SetupPostgresContainer(t)
	defer cleanup()
	repo := NewUserRepository(db, clock.SystemClock{})
	ctx := testutil.TestContext()

	unrecorded := externalUser("legacy@example.com", "", sharedSubject)
	require.NoError(t, repo.Create(ctx, unrecorded))
	_, err := repo.GetByExternalIdentity(ctx, models.ExternalProviderOIDC, sharedSubject)
	assert.ErrorIs(t, err, storage.ErrRecordNotFound, "a link without its provider matches no provider")

	stored, err := repo.GetByEmail(ctx, unrecorded.Email)
	require.NoError(t, err)
	assert.Nil(t, stored.ExternalProviderType)
	require.NoError(t, repo.LinkExternalIdentity(ctx, stored.ID, models.ExternalProviderOIDC, sharedSubject))
	linked, err := repo.GetByID(ctx, stored.ID)
	require.NoError(t, err)
	require.NoError(t, repo.Update(ctx, linked), "an edit after the link keeps the provider")

	found, err := repo.GetByExternalIdentity(ctx, models.ExternalProviderOIDC, sharedSubject)
	require.NoError(t, err)
	assert.Equal(t, unrecorded.ID, found.ID)
	byID, err := repo.GetByID(ctx, unrecorded.ID)
	require.NoError(t, err)
	require.NotNil(t, byID.ExternalProviderType)
	assert.Equal(t, models.ExternalProviderOIDC, *byID.ExternalProviderType)

	other := models.ExternalProviderOAuth2
	noSubject := &models.User{ID: uuid.New(), Email: "nosubject@example.com", IsActive: true, ExternalProviderType: &other}
	assert.Error(t, repo.Create(ctx, noSubject), "a provider needs a subject")
}

func TestUserRepository_GetByUnrecordedExternalLink_FindsOnlyALinkWithoutItsProvider(t *testing.T) {
	if testing.Short() {
		t.Skip("Skipping integration test")
	}
	db, cleanup := SetupPostgresContainer(t)
	defer cleanup()
	repo := NewUserRepository(db, clock.SystemClock{})
	ctx := testutil.TestContext()

	_, err := repo.GetByUnrecordedExternalLink(ctx, sharedSubject)
	assert.ErrorIs(t, err, storage.ErrRecordNotFound)

	require.NoError(t, repo.Create(ctx, externalUser("oidc@example.com", models.ExternalProviderOIDC, sharedSubject)))
	_, err = repo.GetByUnrecordedExternalLink(ctx, sharedSubject)
	assert.ErrorIs(t, err, storage.ErrRecordNotFound, "a link with its provider is not an unrecorded one")

	legacy := externalUser("legacy@example.com", "", sharedSubject)
	require.NoError(t, repo.Create(ctx, legacy))
	found, err := repo.GetByUnrecordedExternalLink(ctx, sharedSubject)
	require.NoError(t, err)
	assert.Equal(t, legacy.ID, found.ID)
	assert.Error(t, repo.Create(ctx, externalUser("again@example.com", "", sharedSubject)),
		"one unrecorded link per subject")
}
