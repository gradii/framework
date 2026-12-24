package db

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	contractsdb "github.com/gradii/framework/contracts/database/db"
)

// This file ports Laravel's tests/Integration/Database/QueryBuilderWhereLikeTest.php (12.x) onto
// the framework DB query builder (`contracts/database/db`), running all 6 corpus tests against a
// real sqlite database in exact corpus order.

type qbLikeUser struct {
	ID    int64  `db:"id"`
	Name  string `db:"name"`
	Email string `db:"email"`
}

func newQueryBuilderWhereLikeDB(t *testing.T) contractsdb.DB {
	t.Helper()

	conn := newSQLiteIntegrationDB(t)
	runDBSchema(t, conn,
		`create table users (id integer primary key autoincrement, name varchar(200) not null, email text not null)`,
	)

	_, err := conn.Table("users").Insert([]map[string]any{
		{"name": "John Doe", "email": "John.Doe@example.com"},
		{"name": "Jane Doe", "email": "janedoe@example.com"},
		{"name": "Dale doe", "email": "Dale.Doe@example.com"},
		{"name": "Earl Smith", "email": "Earl.Smith@example.com"},
		{"name": "tim smith", "email": "tim.smith@example.com"},
	})
	require.NoError(t, err)

	return conn
}

func TestQueryBuilderWhereLike_WhereLike(t *testing.T) {
	conn := newQueryBuilderWhereLikeDB(t)

	var users []qbLikeUser
	require.NoError(t, conn.Table("users").WhereLike("email", "john.doe@example.com").Get(&users))
	require.Len(t, users, 1)
	assert.Equal(t, "John.Doe@example.com", users[0].Email)

	count, err := conn.Table("users").WhereNotLike("email", "john.doe@example.com").Count()
	require.NoError(t, err)
	assert.Equal(t, int64(4), count)
}

func TestQueryBuilderWhereLike_WhereLikeWithPercentWildcard(t *testing.T) {
	conn := newQueryBuilderWhereLikeDB(t)

	count, err := conn.Table("users").WhereLike("email", "%@example.com").Count()
	require.NoError(t, err)
	assert.Equal(t, int64(5), count)

	notDoeCount, err := conn.Table("users").WhereNotLike("email", "%Doe%").Count()
	require.NoError(t, err)
	assert.Equal(t, int64(2), notDoeCount)

	var users []qbLikeUser
	require.NoError(t, conn.Table("users").WhereLike("email", "john%").Get(&users))
	require.Len(t, users, 1)
	assert.Equal(t, "John.Doe@example.com", users[0].Email)
}

func TestQueryBuilderWhereLike_WhereLikeWithUnderscoreWildcard(t *testing.T) {
	conn := newQueryBuilderWhereLikeDB(t)

	var users []qbLikeUser
	require.NoError(t, conn.Table("users").WhereLike("email", "_a_e_%@example.com").OrderBy("id").Get(&users))
	require.Len(t, users, 2)
	assert.Equal(t, "janedoe@example.com", users[0].Email)
	assert.Equal(t, "Dale.Doe@example.com", users[1].Email)
}

func TestQueryBuilderWhereLike_WhereLikeCaseSensitive(t *testing.T) {
	conn := newQueryBuilderWhereLikeDB(t)

	var users []qbLikeUser
	require.NoError(t, conn.Table("users").WhereLike("email", "john.doe@example.com", true).Get(&users))
	assert.Empty(t, users)

	users = nil
	require.NoError(t, conn.Table("users").WhereLike("email", "tim.smith@example.com", true).Get(&users))
	require.Len(t, users, 1)
	assert.Equal(t, "tim.smith@example.com", users[0].Email)

	count, err := conn.Table("users").WhereNotLike("email", "john.doe@example.com", true).Count()
	require.NoError(t, err)
	assert.Equal(t, int64(5), count)
}

func TestQueryBuilderWhereLike_WhereLikeWithPercentWildcardCaseSensitive(t *testing.T) {
	conn := newQueryBuilderWhereLikeDB(t)

	count, err := conn.Table("users").WhereLike("email", "%Doe@example.com", true).Count()
	require.NoError(t, err)
	assert.Equal(t, int64(2), count)

	notSmithCount, err := conn.Table("users").WhereNotLike("email", "%smith%", true).Count()
	require.NoError(t, err)
	assert.Equal(t, int64(4), notSmithCount)

	var users []qbLikeUser
	require.NoError(t, conn.Table("users").WhereLike("email", "%Doe@example.com", true).OrderBy("id").Get(&users))
	require.Len(t, users, 2)
	assert.Equal(t, "John.Doe@example.com", users[0].Email)
	assert.Equal(t, "Dale.Doe@example.com", users[1].Email)
}

func TestQueryBuilderWhereLike_WhereLikeWithUnderscoreWildcardCaseSensitive(t *testing.T) {
	conn := newQueryBuilderWhereLikeDB(t)

	var users []qbLikeUser
	require.NoError(t, conn.Table("users").WhereLike("email", "j__edoe@example.com", true).Get(&users))
	require.Len(t, users, 1)
	assert.Equal(t, "janedoe@example.com", users[0].Email)

	users = nil
	require.NoError(t, conn.Table("users").WhereNotLike("email", "%_oe@example.com", true).OrderBy("id").Get(&users))
	require.Len(t, users, 2)
	assert.Equal(t, "Earl.Smith@example.com", users[0].Email)
	assert.Equal(t, "tim.smith@example.com", users[1].Email)
}
