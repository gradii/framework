package tests

import (
	"database/sql"
	"os"
	"reflect"
	"testing"
	"time"

	contractsschema "github.com/gradii/framework/contracts/database/schema"
	"github.com/gradii/framework/support/carbon"
	"github.com/gradii/sqlite"
	"github.com/gradii/sqlserver"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type timestampReviewModel[T any] struct {
	ID        int    `gorm:"column:id;primaryKey"`
	Label     string `gorm:"column:label"`
	CreatedAt T      `gorm:"column:created_at;autoCreateTime"`
	UpdatedAt T      `gorm:"column:updated_at;autoUpdateTime"`
}

func (timestampReviewModel[T]) TableName() string { return "review_timestamps" }

type timestampReviewCase struct {
	name string
	run  func(t *testing.T, fixture *TestQuery, id *int, manual, manualUpdate time.Time)
}

func timestampReviewShape[T any](name string, convert func(time.Time) T) timestampReviewCase {
	newModel := func(id int, value *time.Time) *timestampReviewModel[T] {
		model := &timestampReviewModel[T]{ID: id, Label: "timestamp"}
		if value != nil {
			model.CreatedAt, model.UpdatedAt = convert(*value), convert(*value)
		}
		return model
	}

	return timestampReviewCase{
		name: name,
		run: func(t *testing.T, fixture *TestQuery, id *int, manual, manualUpdate time.Time) {
			create := func(t *testing.T, stamp *time.Time) *timestampReviewModel[T] {
				t.Helper()
				*id++
				model := newModel(*id, stamp)
				require.NoError(t, fixture.Query[timestampReviewModel[T]]().Create(model))
				return model
			}
			read := func(t *testing.T, targetID int) *timestampReviewModel[T] {
				t.Helper()
				loaded, err := fixture.Query[timestampReviewModel[T]]().Where("id", targetID).First()
				require.NoError(t, err)
				require.NotNil(t, loaded)
				return loaded
			}
			t.Run("CreateAutomatic", func(t *testing.T) {
				started := time.Now()
				model := create(t, nil)
				loaded := read(t, *id)
				for _, field := range []string{"CreatedAt", "UpdatedAt"} {
					assertTimestampReviewNow(t, model, field, started)
					assertTimestampReviewNow(t, loaded, field, started)
				}
				created, updated := timestampReviewField(model, "CreatedAt"), timestampReviewField(model, "UpdatedAt")
				if created.Kind() == reflect.Pointer && !created.IsNil() && !updated.IsNil() {
					assert.NotEqual(t, created.Pointer(), updated.Pointer(), "automatic timestamps must own independent pointer storage")
				}
				// Mutating the update timestamp must not mutate a created timestamp
				// through a shared pointer, even when the database row stays correct.
				createdBefore := timestampReviewTime(t, created.Interface())
				_, err := fixture.Query[timestampReviewModel[T]]().Model(model).Where("id", *id).Update("updated_at", manualUpdate)
				require.NoError(t, err)
				assertTimestampReviewEqual(t, model, "CreatedAt", createdBefore)
				assertTimestampReviewEqual(t, model, "UpdatedAt", manualUpdate)
			})
			t.Run("CreateManual", func(t *testing.T) {
				create(t, &manual)
				loaded := read(t, *id)
				assertTimestampReviewEqual(t, loaded, "CreatedAt", manual)
				assertTimestampReviewEqual(t, loaded, "UpdatedAt", manual)
			})
			t.Run("CreateUnaddressableValue", func(t *testing.T) {
				*id++
				model := *newModel(*id, nil)
				started := time.Now()
				require.NoError(t, fixture.EngineQuery().Create(model))
				loaded := read(t, *id)
				assertTimestampReviewNow(t, loaded, "CreatedAt", started)
				assertTimestampReviewNow(t, loaded, "UpdatedAt", started)
			})
			t.Run("SaveAutomatic", func(t *testing.T) {
				create(t, &manual)
				model := read(t, *id)
				model.Label = "saved"
				started := time.Now()
				require.NoError(t, fixture.Query[timestampReviewModel[T]]().Save(model))
				// The loaded updated_at was not changed, so the save stamps it at save time — the
				// loaded value is not written back — while the untouched manual created_at stays
				// out of the update (dirty-only; oracle /tmp/save11/semantics_probe.php case 1).
				assertTimestampReviewEqual(t, model, "CreatedAt", manual)
				assertTimestampReviewNow(t, model, "UpdatedAt", started)
				loaded := read(t, *id)
				assertTimestampReviewEqual(t, loaded, "CreatedAt", manual)
				assertTimestampReviewNow(t, loaded, "UpdatedAt", started)
			})
			t.Run("SaveNulledUpdatedAtIsWrittenAsGiven", func(t *testing.T) {
				create(t, &manual)
				model := read(t, *id)
				var zero T
				model.UpdatedAt = zero
				model.Label = "nulled"
				require.NoError(t, fixture.Query[timestampReviewModel[T]]().WithZero("updated_at").Save(model))
				// Laravel writes NULL for a zeroed, dirty updated_at (oracle, executed,
				// /tmp/save11/null_updated_at_probe.php). The port keeps no loaded values since
				// 2026-11-06 (user decision), so the caller names the column with WithZero to say
				// the zero is meant; Save would otherwise stamp it.
				assertTimestampReviewEqual(t, model, "CreatedAt", manual)
				assertTimestampReviewEqual(t, model, "UpdatedAt", time.Time{})
				loaded := read(t, *id)
				assertTimestampReviewEqual(t, loaded, "CreatedAt", manual)
				assertTimestampReviewEqual(t, loaded, "UpdatedAt", time.Time{})
			})
			t.Run("SaveManual", func(t *testing.T) {
				create(t, &manual)
				model := read(t, *id)
				model.UpdatedAt = convert(manualUpdate)
				// A carried updated_at could be the loaded one, so Save stamps unless Select names
				// the column (no loaded-value tracking since 2026-11-06, user decision).
				require.NoError(t, fixture.Query[timestampReviewModel[T]]().Select("label", "updated_at").Save(model))
				loaded := read(t, *id)
				assertTimestampReviewEqual(t, loaded, "CreatedAt", manual)
				assertTimestampReviewEqual(t, loaded, "UpdatedAt", manualUpdate)
			})
			t.Run("UpdateAutomatic", func(t *testing.T) {
				model := create(t, &manual)
				started := time.Now()
				_, err := fixture.Query[timestampReviewModel[T]]().Model(model).Where("id", *id).Update("label", "updated")
				require.NoError(t, err)
				assertTimestampReviewEqual(t, model, "CreatedAt", manual)
				assertTimestampReviewNow(t, model, "UpdatedAt", started)
				loaded := read(t, *id)
				assertTimestampReviewEqual(t, loaded, "CreatedAt", manual)
				assertTimestampReviewNow(t, loaded, "UpdatedAt", started)
			})
			t.Run("UpdateManual", func(t *testing.T) {
				model := create(t, &manual)
				_, err := fixture.Query[timestampReviewModel[T]]().Model(model).Where("id", *id).Update(map[string]any{"label": "updated", "updated_at": convert(manualUpdate)})
				require.NoError(t, err)
				assertTimestampReviewEqual(t, model, "CreatedAt", manual)
				assertTimestampReviewEqual(t, model, "UpdatedAt", manualUpdate)
				loaded := read(t, *id)
				assertTimestampReviewEqual(t, loaded, "CreatedAt", manual)
				assertTimestampReviewEqual(t, loaded, "UpdatedAt", manualUpdate)
			})
			t.Run("ReadNullIntoPreviouslyPopulatedFields", func(t *testing.T) {
				*id++
				_, err := fixture.DB().Table("review_timestamps").Insert(map[string]any{"id": *id, "label": "null timestamps", "created_at": nil, "updated_at": nil})
				require.NoError(t, err)
				loaded := newModel(0, &manual)
				require.NoError(t, fixture.EngineQuery().Where("id", *id).First(loaded))
				for _, fieldName := range []string{"CreatedAt", "UpdatedAt"} {
					field := timestampReviewField(loaded, fieldName)
					if field.Kind() == reflect.Pointer {
						assert.True(t, field.IsNil(), "SQL NULL must restore a nil pointer")
					} else {
						expected := reflect.New(field.Type())
						expected.Elem().Set(reflect.ValueOf(convert(manual)))
						if scanner, ok := expected.Interface().(sql.Scanner); ok {
							// A value Scanner owns its NULL semantics. Carbon's Scan(nil)
							// keeps the prior value; the ORM must preserve that contract.
							require.NoError(t, scanner.Scan(nil))
							assertTimestampReviewEqual(t, loaded, fieldName, timestampReviewTime(t, expected.Elem().Interface()))
						} else {
							assert.True(t, timestampReviewTime(t, field.Interface()).IsZero())
						}
					}
				}
			})
			if reflect.TypeFor[T]().Kind() == reflect.Pointer {
				t.Run("UpdateSharedManualPointer", func(t *testing.T) {
					*id++
					shared := convert(manual)
					model := newModel(*id, nil)
					model.CreatedAt = shared
					model.UpdatedAt = shared
					require.NoError(t, fixture.Query[timestampReviewModel[T]]().Create(model))
					for _, source := range []struct {
						value any
						want  time.Time
					}{{manualUpdate, manualUpdate}, {shared, manual}} {
						_, err := fixture.Query[timestampReviewModel[T]]().Model(model).Where("id", *id).Update("updated_at", source.value)
						require.NoError(t, err)
						assert.True(t, manual.Equal(timestampReviewTime(t, shared)), "caller-owned time must not change")
						assertTimestampReviewEqual(t, model, "CreatedAt", manual)
						assertTimestampReviewEqual(t, model, "UpdatedAt", source.want)
						assert.NotEqual(t, timestampReviewField(model, "CreatedAt").Pointer(), timestampReviewField(model, "UpdatedAt").Pointer())
						loaded := read(t, *id)
						assertTimestampReviewEqual(t, loaded, "CreatedAt", manual)
						assertTimestampReviewEqual(t, loaded, "UpdatedAt", source.want)
					}
				})
			}
			t.Run("BulkAutomaticValues", func(t *testing.T) {
				batch := make([]timestampReviewModel[T], 2)
				ids := make([]int, 2)
				for i := range 2 {
					*id++
					ids[i] = *id
					batch[i] = *newModel(*id, nil)
				}
				started := time.Now()
				require.NoError(t, fixture.Query[timestampReviewModel[T]]().CreateMany(batch))
				for i := range batch {
					assertTimestampReviewNow(t, &batch[i], "CreatedAt", started)
					assertTimestampReviewNow(t, &batch[i], "UpdatedAt", started)
				}
				for _, targetID := range ids {
					loaded := read(t, targetID)
					assertTimestampReviewNow(t, loaded, "CreatedAt", started)
					assertTimestampReviewNow(t, loaded, "UpdatedAt", started)
				}
			})
			t.Run("BulkManualValues", func(t *testing.T) {
				batch := make([]timestampReviewModel[T], 2)
				ids := make([]int, 2)
				for i := range 2 {
					*id++
					ids[i] = *id
					batch[i] = *newModel(*id, &manual)
				}
				require.NoError(t, fixture.Query[timestampReviewModel[T]]().CreateMany(batch))
				for i, targetID := range ids {
					loaded := read(t, targetID)
					for _, field := range []string{"CreatedAt", "UpdatedAt"} {
						assertTimestampReviewEqual(t, &batch[i], field, manual)
						assertTimestampReviewEqual(t, loaded, field, manual)
					}
				}
			})
			t.Run("BulkAutomaticPointers", func(t *testing.T) {
				batch := make([]*timestampReviewModel[T], 2)
				ids := make([]int, 2)
				for i := range 2 {
					*id++
					ids[i] = *id
					batch[i] = newModel(*id, nil)
				}
				started := time.Now()
				require.NoError(t, fixture.Query[timestampReviewModel[T]]().CreatePtrs(batch))
				for i := range batch {
					assertTimestampReviewNow(t, batch[i], "CreatedAt", started)
					assertTimestampReviewNow(t, batch[i], "UpdatedAt", started)
				}
				for _, targetID := range ids {
					loaded := read(t, targetID)
					assertTimestampReviewNow(t, loaded, "CreatedAt", started)
					assertTimestampReviewNow(t, loaded, "UpdatedAt", started)
				}
			})
			t.Run("BulkManualPointers", func(t *testing.T) {
				batch := make([]*timestampReviewModel[T], 2)
				ids := make([]int, 2)
				for i := range 2 {
					*id++
					ids[i] = *id
					batch[i] = newModel(*id, &manual)
				}
				require.NoError(t, fixture.Query[timestampReviewModel[T]]().CreatePtrs(batch))
				for i, targetID := range ids {
					loaded := read(t, targetID)
					for _, field := range []string{"CreatedAt", "UpdatedAt"} {
						assertTimestampReviewEqual(t, batch[i], field, manual)
						assertTimestampReviewEqual(t, loaded, field, manual)
					}
				}
			})
		},
	}
}

func timestampReviewCases() []timestampReviewCase {
	return []timestampReviewCase{
		timestampReviewShape("carbon.DateTime", func(t time.Time) carbon.DateTime { return *carbon.NewDateTime(carbon.FromStdTime(t)) }),
		timestampReviewShape("pointer_carbon.DateTime", func(t time.Time) *carbon.DateTime { return carbon.NewDateTime(carbon.FromStdTime(t)) }),
		timestampReviewShape("time.Time", func(t time.Time) time.Time { return t }),
		timestampReviewShape("pointer_time.Time", func(t time.Time) *time.Time { return &t }),
	}
}

func timestampReviewTime(t *testing.T, value any) time.Time {
	t.Helper()
	if value == nil || reflect.ValueOf(value).IsZero() {
		return time.Time{}
	}
	switch value := value.(type) {
	case time.Time:
		return value
	case *time.Time:
		return *value
	case carbon.DateTime:
		return value.StdTime()
	case *carbon.DateTime:
		if reflect.ValueOf(*value).IsZero() {
			return time.Time{}
		}
		return value.StdTime()
	default:
		t.Fatalf("unexpected timestamp type %T", value)
		return time.Time{}
	}
}

func timestampReviewField(model any, name string) reflect.Value {
	return reflect.ValueOf(model).Elem().FieldByName(name)
}

func assertTimestampReviewNow(t *testing.T, model any, field string, started time.Time) {
	t.Helper()
	actual := timestampReviewTime(t, timestampReviewField(model, field).Interface())
	assert.False(t, actual.IsZero(), "%s must be automatically populated", field)
	assert.True(t, !actual.Before(started.Add(-time.Second)) && !actual.After(time.Now().Add(time.Second)), "%s=%s is outside the operation window", field, actual)
}

func assertTimestampReviewEqual(t *testing.T, model any, field string, want time.Time) {
	t.Helper()
	actual := timestampReviewTime(t, timestampReviewField(model, field).Interface())
	assert.True(t, want.Equal(actual), "%s: want %s, got %s", field, want, actual)
}

func TestTimestampsInNonUTCAppTimezoneOnSQLite(t *testing.T) {
	previous := carbon.DefaultTimezone()
	carbon.SetTimezone("Asia/Shanghai")
	t.Cleanup(func() { carbon.SetTimezone(previous) })

	now := carbon.Parse("2026-07-02 08:04:05")
	carbon.SetTestNow(now)
	t.Cleanup(carbon.ClearTestNow)

	fixture := NewTestQueryBuilder().Sqlite("", false)
	schema := newSchema(fixture, map[string]*TestQuery{sqlite.Name: fixture})
	require.NoError(t, schema.Create("review_tz_timestamps", func(b contractsschema.Blueprint) {
		b.Integer("id")
		b.Primary("id")
		b.String("label")
		b.Timestamps()
	}))
	t.Cleanup(func() {
		assert.NoError(t, schema.DropIfExists("review_tz_timestamps"))
		assert.NoError(t, fixture.DB().Purge())
		database, err := fixture.Driver().Docker()
		if assert.NoError(t, err) {
			assert.NoError(t, database.Shutdown())
		}
	})

	type tzModel struct {
		ID        int              `gorm:"column:id;primaryKey" db:"id"`
		Label     string           `gorm:"column:label" db:"label"`
		CreatedAt *carbon.DateTime `gorm:"column:created_at;autoCreateTime" db:"created_at"`
		UpdatedAt time.Time        `gorm:"column:updated_at;autoUpdateTime" db:"updated_at"`
	}

	record := tzModel{ID: 1, Label: "orm"}
	require.NoError(t, fixture.EngineQuery().Table("review_tz_timestamps").Create(&record))
	assert.Equal(t, "Asia/Shanghai", record.CreatedAt.Timezone())
	assert.Equal(t, "Asia/Shanghai", record.UpdatedAt.Location().String())

	// Filtering by in-memory app-timezone timestamps matches UTC-encoded SQLite rows.
	var matched tzModel
	require.NoError(t, fixture.EngineQuery().Table("review_tz_timestamps").
		Where("created_at", record.CreatedAt).
		Where("updated_at", ">=", record.UpdatedAt.Add(-time.Second)).
		First(&matched))
	assert.Equal(t, 1, matched.ID)
	assert.Equal(t, now.StdTime(), matched.CreatedAt.StdTime())
	assert.Equal(t, now.StdTime(), matched.UpdatedAt)

	// DB facade queries share the same UTC binding normalization and app-timezone hydration.
	var dbLoaded tzModel
	require.NoError(t, fixture.DB().Table("review_tz_timestamps").
		Where("created_at", record.CreatedAt).
		First(&dbLoaded))
	assert.Equal(t, 1, dbLoaded.ID)
	assert.Equal(t, now.StdTime(), dbLoaded.CreatedAt.StdTime())
	assert.Equal(t, now.StdTime(), dbLoaded.UpdatedAt)
}

func TestTimestampShapesReview(t *testing.T) {
	queries := NewTestQueryBuilder().All("", false)
	if queries[sqlserver.Name] == nil && os.Getenv("GRADII_TEST_SQLSERVER_DSN") != "" {
		queries[sqlserver.Name] = NewTestQueryBuilder().SqlserverWithTimezone("UTC")
	}
	manual := time.Date(2001, 2, 3, 4, 5, 6, 0, time.UTC)
	manualUpdate := manual.AddDate(1, 0, 0)
	for name, fixture := range queries {
		t.Run(name, func(t *testing.T) {
			schema := newSchema(fixture, queries)
			require.NoError(t, schema.Create("review_timestamps", func(b contractsschema.Blueprint) {
				b.Integer("id")
				b.Primary("id")
				b.String("label")
				b.TimestampTz("created_at").Nullable()
				b.TimestampTz("updated_at").Nullable()
			}))
			t.Cleanup(func() {
				assert.NoError(t, schema.DropIfExists("review_timestamps"))
				if name == sqlite.Name {
					// Release the unique pool before deleting the fixture's database file.
					assert.NoError(t, fixture.DB().Purge())
					database, err := fixture.Driver().Docker()
					if assert.NoError(t, err) {
						assert.NoError(t, database.Shutdown())
					}
				}
			})
			id := 0
			for _, tc := range timestampReviewCases() {
				t.Run(tc.name, func(t *testing.T) {
					tc.run(t, fixture, &id, manual, manualUpdate)
				})
			}
		})
	}
}
