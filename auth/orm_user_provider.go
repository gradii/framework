package auth

import (
	contractsauth "github.com/gradii/framework/contracts/auth"
	"github.com/gradii/framework/contracts/database/orm"
	"github.com/gradii/framework/contracts/http"
	databaseorm "github.com/gradii/framework/database/orm"
	"github.com/gradii/framework/errors"
)

var _ contractsauth.UserProviderFunc = NewOrmUserProvider

type OrmUserProvider struct {
	ctx http.Context
	orm orm.Engine
}

// NewOrmUserProvider keeps the ORM facade it resolves for the provider's own
// lifetime, so a caller must not keep the provider across Orm.Fresh.
func NewOrmUserProvider(ctx http.Context) (contractsauth.UserProvider, error) {
	ormFacade := makeOrm()
	if ormFacade == nil {
		return nil, errors.OrmFacadeNotSet.SetModule(errors.ModuleAuth)
	}

	return &OrmUserProvider{
		ctx: ctx,
		orm: ormFacade,
	}, nil
}

// GetID implements auth.UserProvider.
func (r *OrmUserProvider) GetID(user any) (any, error) {
	return databaseorm.GetID(user), nil
}

// RetriveByID implements auth.UserProvider.
//
// The id is passed as a bare value, which the ORM resolves against the model's primary key. That is
// the same shape the relation writers use, and it keeps this package free of GORM's clause types.
func (r *OrmUserProvider) RetriveByID(user any, id any) error {
	// The HTTP context may be pooled and reused after the request, while database/sql
	// can still be reading it, so hand over the context it wraps instead.
	return r.orm.WithContext(r.ctx.Context()).NewQuery().FindOrFail(user, id)
}
