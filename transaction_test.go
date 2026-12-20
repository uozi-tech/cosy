package cosy

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/spf13/cast"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/uozi-tech/cosy/model"
	"github.com/uozi-tech/cosy/router"
	"github.com/uozi-tech/cosy/sandbox"
)

type TxItem struct {
	model.Model
	Name string `json:"name"`
}

// Every way through a chain has to give the connection of its transaction back.
func TestWithTransactionReleasesTheConnection(t *testing.T) {
	sandbox.NewInstance("app.ini", "pgsql").RegisterModels(TxItem{}).Run(func(*sandbox.Instance) {
		db := model.UseDB(context.Background())
		pool, err := db.DB()
		require.NoError(t, err)
		item := TxItem{Name: "existing"}
		require.NoError(t, db.Create(&item).Error)

		type core = Ctx[TxItem]
		respond := func(ctx *core) { ctx.JSON(http.StatusOK, gin.H{"message": "ok"}) }
		create := gin.H{"name": "x"}
		var cancelRequest context.CancelFunc
		var inUse int
		tests := []struct {
			name      string
			body      gin.H
			handle    func(ctx *core)
			status    int
			persisted bool
		}{
			{"create", create, (*core).Create, http.StatusOK, true},
			{"validation fails", gin.H{}, (*core).Create, http.StatusNotAcceptable, false},
			{"custom validation fails", gin.H{}, func(ctx *core) { ctx.Custom(respond) }, http.StatusNotAcceptable, false},
			{"hook aborts", create, func(ctx *core) {
				ctx.ExecutedHook(func(ctx *core) { ctx.AbortWithError(NewError(1, "no")) }).Create()
			}, http.StatusInternalServerError, false},
			{"hook panics", create, func(ctx *core) {
				ctx.ExecutedHook(func(*core) { panic("boom") }).Create()
			}, http.StatusInternalServerError, false},
			{"custom callback panics", create, func(ctx *core) {
				ctx.Custom(func(ctx *core) {
					require.NoError(t, ctx.Tx.Create(&TxItem{Name: "x"}).Error)
					panic("boom")
				})
			}, http.StatusInternalServerError, false},
			{"hook rolls back and goes on", create, func(ctx *core) {
				ctx.ExecutedHook((*core).RollbackTransaction).Create()
			}, http.StatusOK, false},
			{"hook ends the transaction itself", create, func(ctx *core) {
				ctx.ExecutedHook(func(ctx *core) { assert.NoError(t, ctx.Tx.Commit().Error) }).Create()
			}, http.StatusOK, true},
			{"hook ignores an error of its own query", create, func(ctx *core) {
				ctx.ExecutedHook(func(ctx *core) {
					ctx.Tx = ctx.Tx.Where("name = ?", "nobody")
					assert.Error(t, ctx.Tx.First(&TxItem{}).Error)
				}).Create()
			}, http.StatusOK, true},
			// PostgreSQL turns the commit of a failed transaction into a rollback
			{"commit fails", create, func(ctx *core) {
				ctx.ExecutedHook(func(ctx *core) { assert.Error(t, ctx.Tx.Exec("SELECT 1/0").Error) }).Create()
			}, http.StatusInternalServerError, false},
			{"commit fails after the response", create, func(ctx *core) {
				ctx.Custom(func(ctx *core) {
					require.NoError(t, ctx.Tx.Create(&TxItem{Name: "x"}).Error)
					assert.Error(t, ctx.Tx.Exec("SELECT 1/0").Error)
					respond(ctx)
				})
			}, http.StatusOK, false},
			{"with the transaction begun twice", create, func(ctx *core) { ctx.WithTransaction().Create() }, http.StatusOK, true},
			{"hook brings its own transaction", create, func(ctx *core) {
				ctx.BeforeExecuteHook(func(ctx *core) { ctx.Tx = model.UseDB(ctx.Context).Begin() }).Create()
			}, http.StatusOK, true},
			{"hook brings its own transaction and aborts", create, func(ctx *core) {
				ctx.BeforeExecuteHook(func(ctx *core) { ctx.Tx = model.UseDB(ctx.Context).Begin() }).
					ExecutedHook(func(ctx *core) { ctx.AbortWithError(NewError(1, "no")) }).Create()
			}, http.StatusInternalServerError, false},
			{"the request is canceled before the commit", create, func(ctx *core) {
				ctx.ExecutedHook(func(ctx *core) {
					cancelRequest()
					// until the driver has rolled back
					assert.Eventually(t, func() bool { return pool.Stats().InUse <= inUse }, time.Second, time.Millisecond)
				}).Create()
			}, http.StatusInternalServerError, false},
			{"get", nil, (*core).Get, http.StatusOK, false},
			{"get panics", nil, func(ctx *core) { ctx.ExecutedHook(func(*core) { panic("boom") }).Get() },
				http.StatusInternalServerError, false},
			{"list", nil, (*core).PagingList, http.StatusOK, false},
			{"destroy panics", nil, func(ctx *core) { ctx.BeforeExecuteHook(func(*core) { panic("boom") }).Destroy() },
				http.StatusInternalServerError, false},
		}

		router.GetEngine().ContextWithFallback = true
		var handle func(ctx *core)
		router.GetEngine().Any("/tx_items/:id", func(c *gin.Context) {
			handle(Core[TxItem](c).SetValidRules(gin.H{"name": "required"}).WithTransaction())
		})
		path := "/tx_items/" + cast.ToString(item.ID)

		for _, tt := range tests {
			t.Run(tt.name, func(t *testing.T) {
				require.NoError(t, db.Unscoped().Delete(&TxItem{}, "name = ?", "x").Error)
				inUse = pool.Stats().InUse
				handle = tt.handle

				// Queries do not end with the request by default. Here they do, so
				// that a leaked transaction cannot block the cleanup of the sandbox.
				ctx, cancel := context.WithCancel(t.Context())
				defer cancel()
				cancelRequest = cancel
				body, err := json.Marshal(tt.body)
				require.NoError(t, err)
				recorder := httptest.NewRecorder()
				router.GetEngine().ServeHTTP(recorder,
					httptest.NewRequestWithContext(ctx, http.MethodPost, path, bytes.NewReader(body)))

				assert.Equal(t, tt.status, recorder.Code, recorder.Body.String())
				var created int64
				require.NoError(t, db.Model(&TxItem{}).Where("name = ?", "x").Count(&created).Error)
				assert.Equal(t, tt.persisted, created == 1)
				assert.Eventually(t, func() bool { return pool.Stats().InUse <= inUse }, time.Second, time.Millisecond,
					"the connection was not returned")
			})
		}
	})
}

func TestWithTransactionFromAHook(t *testing.T) {
	sandbox.NewInstance("app.ini", "pgsql").RegisterModels(TxItem{}).Run(func(instance *sandbox.Instance) {
		db := model.UseDB(context.Background())
		pool, err := db.DB()
		require.NoError(t, err)
		var fail bool
		router.GetEngine().POST("/tx_items", func(c *gin.Context) {
			Core[TxItem](c).SetValidRules(gin.H{"name": "required"}).
				BeforeDecodeHook(func(ctx *Ctx[TxItem]) { ctx.WithTransaction() }).
				ExecutedHook(func(ctx *Ctx[TxItem]) {
					if fail {
						ctx.AbortWithError(NewError(1, "no"))
					}
				}).Create()
		})

		for _, fail = range []bool{false, true} {
			inUse := pool.Stats().InUse
			_, err := instance.GetClient().Post("/tx_items", gin.H{"name": "x"})
			require.NoError(t, err)
			assert.LessOrEqual(t, pool.Stats().InUse, inUse)
			var count int64
			require.NoError(t, db.Model(&TxItem{}).Count(&count).Error)
			assert.EqualValues(t, 1, count, "only the first one was committed")
		}
	})
}
