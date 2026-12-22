package codegraph

import (
	"strings"
	"testing"
	"time"

	gts "github.com/odvcencio/gotreesitter"
	"github.com/odvcencio/gotreesitter/grammars"
)

// === issue #233 回归 ===
//
// 解析被预算掐断时,gotreesitter 返回的是**残缺但看起来正常**的树:Parse 的 err 是 nil、
// RootNode().HasError() 也是 false。旧实现只检查这两样,于是把半棵树当完整结果收下 ——
// 8739 行的 Rust 文件只索引出 1 个符号(恰好是文件里第一个定义),而且毫无迹象。
//
// 半份符号比没有更糟:CodeGraph 会自信地回答"查不到这个函数",模型据此以为它不存在;
// 而返回空结果时模型会退回 Grep,至少能找到。所以残缺树一律整份丢弃。

const truncTestSrc = "fn a() {} fn b() {} fn c() {}"

// 在第一个函数结束处报告提前 EOF，解析器可能自行恢复后续定义。
type earlyEOF struct{}

func (earlyEOF) Next() gts.Token {
	const end = uint32(len("fn a() {}"))
	return gts.Token{StartByte: end, EndByte: end}
}

func parseWithEarlyEOF(p *gts.Parser, src []byte) (*gts.Tree, error) {
	return p.ParseWithTokenSource(src, earlyEOF{})
}

func TestTruncatedParse_IsSilent(t *testing.T) {
	e := grammars.DetectLanguage("x.rs")
	if e == nil {
		t.Skip("rust 语法未注册")
	}
	tree, err := parseWithEarlyEOF(gts.NewParser(e.Language()), []byte(truncTestSrc))
	if err != nil || tree == nil {
		t.Fatalf("截断应返回树和 nil 错误, got tree=%v err=%v", tree, err)
	}
	defer tree.Release()
	if rt := tree.ParseRuntime(); !rt.TokenSourceEOFEarly {
		t.Fatalf("未触发提前 EOF: %v", rt.StopReason)
	}
	tg, err := gts.NewTagger(e.Language(), grammars.ResolveTagsQuery(*e))
	if err != nil {
		t.Fatal(err)
	}
	defs := 0
	for _, tag := range tg.TagTree(tree) {
		if strings.HasPrefix(tag.Kind, "definition.") {
			defs++
		}
	}
	if tree.RootNode().HasError() {
		t.Fatal("样例应生成无语法错误的残缺树")
	}
	if defs == 0 || defs >= 3 {
		t.Fatalf("截断树应保留部分定义，got %d", defs)
	}
}

// TestParse_RejectsTruncatedTree 核心断言:解析被掐断时,tsParser.Parse 必须返回空结果,
// 而不是残缺的符号表。
func TestParse_RejectsTruncatedTree(t *testing.T) {
	if grammars.DetectLanguage("x.rs") == nil {
		t.Skip("rust 语法未注册")
	}
	p := newTreeSitterParser()

	// 正常预算:应拿到全部符号
	res, err := p.Parse("x.rs", []byte(truncTestSrc))
	if err != nil {
		t.Fatalf("正常解析不应报错: %v", err)
	}
	if len(res.Symbols) < 3 {
		t.Fatalf("正常预算下应索引出全部符号, got %d", len(res.Symbols))
	}
	full := len(res.Symbols)

	before := TruncatedParses()
	res2, err2 := p.parseWith("x.rs", []byte(truncTestSrc), parseWithEarlyEOF)

	if err2 != nil {
		t.Fatalf("截断不该以 error 形式返回(与既有超时处置一致): %v", err2)
	}
	if len(res2.Symbols) != 0 || len(res2.Refs) != 0 || len(res2.Edges) != 0 {
		t.Errorf("解析被掐断时必须整份丢弃,got %d 个符号(完整时 %d)——"+
			"半份符号会让 CodeGraph 自信地答『查不到』,比返回空更糟", len(res2.Symbols), full)
	}
	if got := TruncatedParses(); got <= before {
		t.Errorf("被跳过的文件应计入 TruncatedParses(排查靠它),before=%d after=%d", before, got)
	}
}

// TestParseTimeout_ScalesWithSize 预算随体量放宽 —— 固定 1 秒对几百 KiB 的真实源文件不够,
// 而撞线的后果是静默残缺(issue #233)。
func TestParseTimeout_ScalesWithSize(t *testing.T) {
	cases := []struct{ size int }{{0}, {50 << 10}, {100 << 10}, {317 << 10}, {1 << 20}}
	prev := time.Duration(0)
	for _, c := range cases {
		got := parseTimeout(c.size)
		if got < baseParseTimeout {
			t.Errorf("%d 字节: 预算 %v 低于起步值 %v", c.size, got, baseParseTimeout)
		}
		if got < prev {
			t.Errorf("%d 字节: 预算 %v 小于更小文件的 %v(应单调不减)", c.size, got, prev)
		}
		prev = got
	}
	// 报告人那个 317 KiB 的文件:1 秒不够,放宽后应有明显余量
	if got := parseTimeout(317 << 10); got <= baseParseTimeout {
		t.Errorf("317 KiB 应比起步预算宽裕, got %v", got)
	}
	// 上限有 maxFileSize(1 MiB)兜着,最坏预算不该失控
	if got := parseTimeout(maxFileSize); got > 15*time.Second {
		t.Errorf("最大文件的预算 %v 过大,后台索引会被单文件拖太久", got)
	}
}
