package settings

type App struct {
	PageSize int `json:"page_size"`
	// MaxPageSize caps the page_size a client may ask for in a paged list.
	// 0 uses the built-in default (1000), a negative value disables the cap,
	// so that page_size=-1 returns everything.
	MaxPageSize int    `json:"max_page_size"`
	JwtSecret   string `json:"jwt_secret" protected:"true"`
}

// DefaultMaxPageSize is the page size cap applied when App.MaxPageSize is 0.
const DefaultMaxPageSize = 1000

var AppSettings = &App{
	PageSize: 20,
}

// EffectivePageSize returns the page size to use for the one a client asked
// for, 0 meaning none: PageSize by default, at most MaxPageSize. A negative
// size asks for everything and gets as much as one page may hold.
func (a *App) EffectivePageSize(requested int) int {
	if requested == 0 {
		return a.PageSize
	}
	if a.MaxPageSize < 0 {
		return requested
	}
	limit := a.MaxPageSize
	if limit == 0 {
		limit = DefaultMaxPageSize
	}
	limit = max(limit, a.PageSize) // what a client gets without asking is fine
	if requested < 0 {
		return limit
	}
	return min(requested, limit)
}
