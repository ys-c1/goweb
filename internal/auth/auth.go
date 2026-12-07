// Package auth 把会话 cookie、服务端会话表与子域准入接成 HTTP 守卫。
package auth

import (
	"net/http"

	"goweb/internal/cookiex"
	"goweb/internal/domain"
	"goweb/internal/model"
	"goweb/internal/session"
)

// Authenticator 校验请求携带的会话，并按子域清单做主机准入。
type Authenticator struct {
	Sessions *session.Store
	Registry *domain.Registry
}

// ErrHostNotAllowed 表示请求主机不在热更清单内。
type ErrHostNotAllowed struct{ Host string }

func (e *ErrHostNotAllowed) Error() string { return "主机不在子域清单内: " + e.Host }

// Session 取当前请求的会话，顺带滑动续期；无有效会话返回 model.ErrNoSession。
func (a *Authenticator) Session(r *http.Request) (model.Session, error) {
	sid := cookiex.Read(r)
	if sid == "" {
		return model.Session{}, model.ErrNoSession
	}
	sess, err := a.Sessions.Get(sid)
	if err != nil {
		return model.Session{}, err
	}
	_ = a.Sessions.Renew(sid) // 续期失败只可能是并发过期，下次请求自然拦截
	return sess, nil
}

// Middleware 先做主机准入（清单精确匹配），再校验会话；未登录回 401。
// 业务路由把它挂在需要登录的表单页等路径前面即可。
func (a *Authenticator) Middleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		host := stripPort(r.Host)
		if a.Registry != nil && !a.Registry.Allowed(host) {
			http.Error(w, (&ErrHostNotAllowed{Host: host}).Error(), http.StatusForbidden)
			return
		}
		if _, err := a.Session(r); err != nil {
			http.Error(w, model.ErrNoSession.Error(), http.StatusUnauthorized)
			return
		}
		next.ServeHTTP(w, r)
	})
}

func stripPort(host string) string {
	for i := len(host) - 1; i >= 0; i-- {
		if host[i] == ':' {
			return host[:i]
		}
		if host[i] == '.' {
			break
		}
	}
	return host
}
