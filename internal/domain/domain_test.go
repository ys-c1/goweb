package domain

import (
	"strings"
	"testing"
	"time"
)

func sampleCfg() Config {
	return Config{
		ParentDomain: "example.co",
		Subdomains: []Entry{
			{Host: "www.example.co", Biz: "主站"},
			{Host: "form.example.co", Biz: "表单"},
			{Host: "pay.example.co", Biz: "支付"},
		},
	}
}

func TestBuildAndMatch(t *testing.T) {
	reg, err := New(sampleCfg())
	if err != nil {
		t.Fatal(err)
	}
	if reg.ParentDomain() != "example.co" {
		t.Fatalf("父域不对：%s", reg.ParentDomain())
	}
	if !reg.Allowed("form.example.co") || reg.Allowed("evil.example.co") {
		t.Fatal("清单精确匹配失准")
	}
	// 清单外的同树下主机仍在 cookie 作用域内——这正是暴露面核对的关键点。
	if !reg.InScope("legacy.example.co") {
		t.Fatal("同树下任意子域都应在域 cookie 作用域内")
	}
	if reg.InScope("example.co.other.com") || reg.InScope("other.com") {
		t.Fatal("域外主机不应落入作用域")
	}
}

func TestRejectOutOfTree(t *testing.T) {
	cfg := sampleCfg()
	cfg.Subdomains = append(cfg.Subdomains, Entry{Host: "form.other.com"})
	if _, err := New(cfg); err == nil {
		t.Fatal("不属于父域的子域应被拒绝")
	}
}

func TestRejectBadParent(t *testing.T) {
	for _, bad := range []string{"", "*.example.co", "example", "http://example.co", "exa..mple.co"} {
		cfg := sampleCfg()
		cfg.ParentDomain = bad
		if _, err := New(cfg); err == nil {
			t.Fatalf("非法父域 %q 应报错", bad)
		}
	}
}

func TestHotReplaceKeepsOldSnapshotOnBadConfig(t *testing.T) {
	reg, err := New(sampleCfg())
	if err != nil {
		t.Fatal(err)
	}
	bad := Config{ParentDomain: "example.co", Subdomains: []Entry{{Host: "x.other.com"}}}
	if err := reg.Replace(bad); err == nil {
		t.Fatal("脏配置应被拒绝")
	}
	if !reg.Allowed("form.example.co") {
		t.Fatal("替换失败后旧清单必须保持不变")
	}
	good := sampleCfg()
	good.Subdomains = append(good.Subdomains, Entry{Host: "insure.example.co", Biz: "保险"})
	if err := reg.Replace(good); err != nil {
		t.Fatal(err)
	}
	if !reg.Allowed("insure.example.co") {
		t.Fatal("热更后新子域应即时生效，无需改代码")
	}
}

func TestParseAndDedup(t *testing.T) {
	raw := `{"parentDomain":"example.co","subdomains":[
		{"host":"WWW.example.co","biz":"主站"},
		{"host":"www.example.co","biz":"重复"}]}`
	cfg, err := Parse([]byte(raw))
	if err != nil {
		t.Fatal(err)
	}
	reg, err := New(cfg)
	if err != nil {
		t.Fatal(err)
	}
	snap := reg.Snapshot()
	if len(snap.Subdomains) != 1 || snap.Subdomains[0].Host != "www.example.co" {
		t.Fatalf("应归一化并去重：%+v", snap.Subdomains)
	}
}

func TestFileWatcherHotReload(t *testing.T) {
	dir := t.TempDir()
	path := dir + "/domains.json"
	cfg := sampleCfg()
	if err := writeJSON(path, cfg); err != nil {
		t.Fatal(err)
	}
	reg, err := New(cfg)
	if err != nil {
		t.Fatal(err)
	}
	w := NewWatcher(reg, FileSource{Path: path}, 10*time.Millisecond, nil)
	go w.Run()
	defer w.Stop()

	cfg.Subdomains = append(cfg.Subdomains, Entry{Host: "insure.example.co"})
	if err := writeJSON(path, cfg); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(time.Second)
	for time.Now().Before(deadline) {
		if reg.Allowed("insure.example.co") {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatal("热更未在预期时间内生效")
}

func TestSnapshotIsCopy(t *testing.T) {
	reg, _ := New(sampleCfg())
	s := reg.Snapshot()
	s.Subdomains[0].Host = "tampered.example"
	if reg.Allowed("tampered.example") || !reg.Allowed("www.example.co") {
		t.Fatal("快照必须是拷贝，外部修改不得污染注册表")
	}
}

func TestScopeErrorMessage(t *testing.T) {
	err := &ScopeError{Host: "x.other.com", Parent: "example.co"}
	if !strings.Contains(err.Error(), "x.other.com") {
		t.Fatalf("错误信息应带主机名：%s", err)
	}
}
