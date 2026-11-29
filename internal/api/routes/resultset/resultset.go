package resultset

import (
	"github.com/Autumn-27/ScopeSentry/internal/api/handlers/resultset"
	"github.com/Autumn-27/ScopeSentry/internal/api/routes/common"
	"github.com/Autumn-27/ScopeSentry/internal/models"
	"github.com/gin-gonic/gin"
)

func RegisterResultSetRoutes(api *gin.RouterGroup) {
	group := models.RouteGroup{
		Path: "/result-set",
		Routes: []models.Route{
			{Method: "POST", Path: "", Handler: resultset.Create, Middlewares: common.WithAuth()},
			{Method: "GET", Path: "/list", Handler: resultset.List, Middlewares: common.WithAuth()},
			{Method: "GET", Path: "/:id", Handler: resultset.Detail, Middlewares: common.WithAuth()},
			{Method: "POST", Path: "/delete", Handler: resultset.Delete, Middlewares: common.WithAuth()},
		},
	}
	common.RegisterRouteGroup(api, group)
}
