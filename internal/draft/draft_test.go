package draft

import "testing"

func TestSaveGetDrop(t *testing.T) {
	s := New()
	key := Key("sess-1", "signup")
	if _, ok := s.Get(key); ok {
		t.Fatal("空表不应取到草稿")
	}
	s.Save(key, map[string]string{"email": "a@b.com"})
	got, ok := s.Get(key)
	if !ok || got["email"] != "a@b.com" {
		t.Fatalf("草稿存取不对：%v ok=%v", got, ok)
	}
	if s.Len() != 1 {
		t.Fatalf("应有一份草稿，实为 %d", s.Len())
	}

	// 同键覆盖而不是追加。
	s.Save(key, map[string]string{"email": "c@d.com"})
	if got, _ := s.Get(key); got["email"] != "c@d.com" || len(got) != 1 {
		t.Fatalf("覆盖写入不对：%v", got)
	}

	// 同一会话不同页面互不覆盖。
	s.Save(Key("sess-1", "order"), map[string]string{"qty": "1"})
	if s.Len() != 2 {
		t.Fatalf("两页应各存一份，实为 %d", s.Len())
	}

	s.Drop(key)
	if _, ok := s.Get(key); ok {
		t.Fatal("删除后不应再取到")
	}
}

// 存根必须与调用方的 map 脱钩，否则外部改动会悄悄污染已存草稿。
func TestStoreDefensiveCopy(t *testing.T) {
	s := New()
	vals := map[string]string{"k": "v1"}
	s.Save("k1", vals)
	vals["k"] = "v2"
	if got, _ := s.Get("k1"); got["k"] != "v1" {
		t.Fatalf("保存后被外部改动污染：%v", got)
	}
	got, _ := s.Get("k1")
	got["k"] = "v3"
	if again, _ := s.Get("k1"); again["k"] != "v1" {
		t.Fatalf("取回结果被改动后污染存根：%v", again)
	}
}
