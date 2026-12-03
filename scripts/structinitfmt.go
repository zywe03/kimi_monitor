//go:build ignore

// structinitfmt 扫描并修复“同一行初始化 2 个及以上结构体字段或 map 键值对”的写法。
//
// 判定口径：带键的复合字面量（结构体 Field: value、map key: value）中，同一物理行
// 出现 2 个及以上键值对即视为违规。默认不统计位置参数式结构体字面量 T{a, b}；
// 需要时加 -unkeyed。
//
// 用法：
//
//	go run scripts/structinitfmt.go                    # 列出违规行
//	go run scripts/structinitfmt.go -format csv        # CSV 清单
//	go run scripts/structinitfmt.go -format markdown   # Markdown 清单
//	go run scripts/structinitfmt.go -check             # CI：有违规时退出码 1
//	go run scripts/structinitfmt.go -fix               # 原地改写并 gofmt
//	go run scripts/structinitfmt.go -fix -tests=false  # 只改生产代码
//
// gofmt 不会把单行复合字面量拆开，所以需要这个基于 go/ast 的小工具。
package main

import (
	"encoding/csv"
	"encoding/json"
	"flag"
	"fmt"
	"go/ast"
	"go/format"
	"go/parser"
	"go/scanner"
	"go/token"
	"go/types"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"
)

type violationRow struct {
	File          string   `json:"file"`
	Line          int      `json:"line"`
	Column        int      `json:"column"`
	LiteralLine   int      `json:"literal_line"`
	LiteralColumn int      `json:"literal_column"`
	LiteralType   string   `json:"literal_type"`
	Keys          []string `json:"keys"`
	Kind          string   `json:"kind"`
	Scope         string   `json:"scope"`
	Source        string   `json:"source"`
}

type literalInfo struct {
	file        string
	startLine   int
	startColumn int
	kind        string
	keyed       bool
}

type auditReport struct {
	GeneratedAt        string         `json:"generated_at"`
	Root               string         `json:"root"`
	IncludeTests       bool           `json:"include_tests"`
	IncludeUnkeyed     bool           `json:"include_unkeyed"`
	ViolationLines     int            `json:"violation_lines"`
	ViolationLiterals  int            `json:"violation_literals"`
	SingleLineLiterals int            `json:"single_line_literals"`
	PackedLineLiterals int            `json:"packed_line_literals"`
	ProdLines          int            `json:"prod_lines"`
	TestLines          int            `json:"test_lines"`
	UnkeyedSkipped     int            `json:"unkeyed_skipped"`
	ParseErrors        int            `json:"parse_errors"`
	FilesWithIssues    int            `json:"files_with_issues"`
	Rows               []violationRow `json:"rows"`
}

type textEdit struct {
	off  int
	text string
}

func main() {
	root := flag.String("root", ".", "扫描根目录")
	fix := flag.Bool("fix", false, "原地改写为一行一个键值对（并 gofmt）")
	check := flag.Bool("check", false, "有违规时退出码为 1（适合 CI）")
	includeTests := flag.Bool("tests", true, "包含 _test.go")
	includeUnkeyed := flag.Bool("unkeyed", false, "同时处理位置参数式结构体字面量 T{a, b}")
	formatName := flag.String("format", "text", "输出格式: text|csv|markdown|json")
	flag.Parse()

	if *fix && *check {
		fmt.Fprintln(os.Stderr, "-fix 与 -check 不能同时使用")
		os.Exit(2)
	}

	switch *formatName {
	case "text", "csv", "markdown", "json":
	default:
		fmt.Fprintf(os.Stderr, "未知输出格式 %q\n", *formatName)
		os.Exit(2)
	}

	var rows []violationRow
	var literals []literalInfo
	filesWithIssues := make(map[string]bool)
	parseErrors := 0
	unkeyedSkipped := 0
	fixedFiles := 0
	fixedLiterals := 0

	walkErr := filepath.WalkDir(*root, func(path string, d os.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		if d.IsDir() {
			switch d.Name() {
			case ".git", "node_modules", "vendor", "bin", "data", "volumes", "dist":
				return filepath.SkipDir
			}
			return nil
		}
		if !strings.HasSuffix(path, ".go") {
			return nil
		}
		isTest := strings.HasSuffix(path, "_test.go")
		if isTest && !*includeTests {
			return nil
		}
		src, readErr := os.ReadFile(path)
		if readErr != nil {
			fmt.Fprintf(os.Stderr, "读取失败 %s: %v\n", path, readErr)
			return nil
		}
		fileSet := token.NewFileSet()
		file, parseErr := parser.ParseFile(fileSet, path, src, parser.ParseComments)
		if parseErr != nil {
			parseErrors++
			fmt.Fprintf(os.Stderr, "解析失败 %s: %v\n", path, parseErr)
			return nil
		}
		rel, relErr := filepath.Rel(*root, path)
		if relErr != nil {
			rel = path
		}
		rel = filepath.ToSlash(rel)
		scope := "prod"
		if isTest {
			scope = "test"
		}
		lines := strings.Split(string(src), "\n")

		fileRows := 0
		fileLiterals := 0
		var edits []textEdit

		ast.Inspect(file, func(n ast.Node) bool {
			lit, ok := n.(*ast.CompositeLit)
			if !ok {
				return true
			}
			isTarget, keyed := isKeyedLiteral(lit)
			if !isTarget || len(lit.Elts) < 2 {
				return true
			}
			bad := packedLines(fileSet, lit)
			if len(bad) == 0 {
				return true
			}
			if !keyed && !*includeUnkeyed {
				unkeyedSkipped++
				return true
			}
			fileLiterals++
			start := fileSet.Position(lit.Lbrace)
			kind := "packed_line"
			if start.Line == fileSet.Position(lit.Rbrace).Line {
				kind = "single_line"
			}
			literals = append(literals, literalInfo{
				file:        rel,
				startLine:   start.Line,
				startColumn: start.Column,
				kind:        kind,
				keyed:       keyed,
			})
			filesWithIssues[rel] = true
			for _, line := range bad {
				keys, col := keysOnLine(fileSet, lit, line)
				source := ""
				if line-1 >= 0 && line-1 < len(lines) {
					source = strings.TrimSpace(lines[line-1])
				}
				rows = append(rows, violationRow{
					File:          rel,
					Line:          line,
					Column:        col,
					LiteralLine:   start.Line,
					LiteralColumn: start.Column,
					LiteralType:   typeText(lit.Type),
					Keys:          keys,
					Kind:          kind,
					Scope:         scope,
					Source:        source,
				})
				fileRows++
			}
			if *fix {
				edits = append(edits, planEdits(fileSet, src, lit)...)
			}
			return true
		})

		if *fix && len(edits) > 0 {
			sortEdits(edits)
			fixedSrc := applyEdits(src, edits)
			formatted, fmtErr := format.Source(fixedSrc)
			if fmtErr != nil {
				fmt.Fprintf(os.Stderr, "gofmt 失败，跳过 %s: %v\n", rel, fmtErr)
				return nil
			}
			if string(formatted) == string(src) {
				return nil
			}
			info, statErr := os.Stat(path)
			mode := os.FileMode(0o644)
			if statErr == nil {
				mode = info.Mode()
			}
			if writeErr := os.WriteFile(path, formatted, mode); writeErr != nil {
				fmt.Fprintf(os.Stderr, "写入失败 %s: %v\n", rel, writeErr)
				return nil
			}
			fixedFiles++
			fixedLiterals += fileLiterals
			fmt.Fprintf(os.Stderr, "fixed %s (%d 处, %d 行)\n", rel, fileLiterals, fileRows)
		}
		return nil
	})
	if walkErr != nil {
		fmt.Fprintf(os.Stderr, "遍历失败: %v\n", walkErr)
		os.Exit(1)
	}

	sort.Slice(rows, func(i, j int) bool {
		if rows[i].File != rows[j].File {
			return rows[i].File < rows[j].File
		}
		if rows[i].Line != rows[j].Line {
			return rows[i].Line < rows[j].Line
		}
		if rows[i].Column != rows[j].Column {
			return rows[i].Column < rows[j].Column
		}
		return rows[i].LiteralColumn < rows[j].LiteralColumn
	})

	rep := auditReport{
		GeneratedAt:       time.Now().Format("2006-01-02 15:04:05"),
		Root:              *root,
		IncludeTests:      *includeTests,
		IncludeUnkeyed:    *includeUnkeyed,
		ViolationLines:    len(rows),
		ViolationLiterals: len(literals),
		UnkeyedSkipped:    unkeyedSkipped,
		ParseErrors:       parseErrors,
		FilesWithIssues:   len(filesWithIssues),
		Rows:              rows,
	}
	for _, literal := range literals {
		if literal.kind == "single_line" {
			rep.SingleLineLiterals++
		} else {
			rep.PackedLineLiterals++
		}
	}
	for _, r := range rows {
		if r.Scope == "test" {
			rep.TestLines++
		} else {
			rep.ProdLines++
		}
	}

	if *fix {
		fmt.Fprintf(os.Stderr, "完成：改写 %d 个文件、%d 处字面量（%d 行违规）\n", fixedFiles, fixedLiterals, rep.ViolationLines)
		return
	}

	switch *formatName {
	case "json":
		enc := json.NewEncoder(os.Stdout)
		enc.SetIndent("", "  ")
		if err := enc.Encode(rep); err != nil {
			fmt.Fprintf(os.Stderr, "JSON 输出失败: %v\n", err)
			os.Exit(1)
		}
	case "csv":
		writeCSV(os.Stdout, rep)
	case "markdown":
		writeMarkdown(os.Stdout, rep)
	default:
		writeText(os.Stdout, rep)
	}

	if *check && len(rows) > 0 {
		os.Exit(1)
	}
}

// isKeyedLiteral 判断复合字面量是否属于本规则的检查对象。
// 结构体与 map 都以 key: value 形式初始化；显式数组/切片的 key 是下标，排除。
func isKeyedLiteral(lit *ast.CompositeLit) (ok bool, keyed bool) {
	anonymousStruct := false
	switch lit.Type.(type) {
	case *ast.StructType:
		anonymousStruct = true
	case *ast.ArrayType:
		return false, false
	}
	if len(lit.Elts) == 0 {
		return false, false
	}
	keyedCount := 0
	for _, el := range lit.Elts {
		if _, isKV := el.(*ast.KeyValueExpr); isKV {
			keyedCount++
		}
	}
	if keyedCount == 0 {
		return lit.Type != nil || anonymousStruct, false
	}
	if keyedCount != len(lit.Elts) {
		return false, false
	}
	return true, true
}

func packedLines(fileSet *token.FileSet, lit *ast.CompositeLit) []int {
	counts := make(map[int]int)
	for _, el := range lit.Elts {
		counts[fileSet.Position(el.Pos()).Line]++
	}
	var lines []int
	for line, count := range counts {
		if count >= 2 {
			lines = append(lines, line)
		}
	}
	sort.Ints(lines)
	return lines
}

func keysOnLine(fileSet *token.FileSet, lit *ast.CompositeLit, line int) ([]string, int) {
	var keys []string
	column := 0
	for _, el := range lit.Elts {
		pos := fileSet.Position(el.Pos())
		if pos.Line != line {
			continue
		}
		if column == 0 {
			column = pos.Column
		}
		kv, ok := el.(*ast.KeyValueExpr)
		if !ok {
			keys = append(keys, "<positional>")
			continue
		}
		keys = append(keys, types.ExprString(kv.Key))
	}
	return keys, column
}

func typeText(expr ast.Expr) string {
	if expr == nil {
		return "<elided>"
	}
	text := types.ExprString(expr)
	if len(text) > 100 {
		text = text[:97] + "..."
	}
	return text
}

func planEdits(fileSet *token.FileSet, src []byte, lit *ast.CompositeLit) []textEdit {
	if len(lit.Elts) < 2 {
		return nil
	}
	var edits []textEdit
	add := func(pos token.Pos, text string) {
		edits = append(edits, textEdit{
			off:  fileSet.Position(pos).Offset,
			text: text,
		})
	}
	if fileSet.Position(lit.Elts[0].Pos()).Line == fileSet.Position(lit.Lbrace).Line {
		add(lit.Lbrace+1, "\n")
	}
	for i := 1; i < len(lit.Elts); i++ {
		prev := lit.Elts[i-1]
		cur := lit.Elts[i]
		if fileSet.Position(cur.Pos()).Line == fileSet.Position(prev.End()).Line {
			add(cur.Pos(), "\n")
		}
	}
	last := lit.Elts[len(lit.Elts)-1]
	lastEnd := fileSet.Position(last.End())
	rbrace := fileSet.Position(lit.Rbrace)
	if rbrace.Line == lastEnd.Line {
		if !hasComma(src, lastEnd.Offset, rbrace.Offset) {
			add(last.End(), ",")
		}
		add(lit.Rbrace, "\n")
	}
	sortEdits(edits)
	return edits
}

func hasComma(src []byte, from, to int) bool {
	if from < 0 || to > len(src) || from >= to {
		return false
	}
	fset := token.NewFileSet()
	file := fset.AddFile("", fset.Base(), to-from)
	var s scanner.Scanner
	s.Init(file, src[from:to], nil, 0)
	for {
		_, tok, _ := s.Scan()
		if tok == token.EOF {
			return false
		}
		if tok == token.COMMA {
			return true
		}
	}
}

func editPriority(text string) int {
	if text == "," {
		return 0
	}
	return 1
}

func sortEdits(edits []textEdit) {
	sort.SliceStable(edits, func(i, j int) bool {
		if edits[i].off != edits[j].off {
			return edits[i].off < edits[j].off
		}
		return editPriority(edits[i].text) < editPriority(edits[j].text)
	})
}

func applyEdits(src []byte, edits []textEdit) []byte {
	if len(edits) == 0 {
		return src
	}
	out := make([]byte, 0, len(src)+len(edits))
	last := 0
	for _, e := range edits {
		if e.off < last || e.off > len(src) {
			continue
		}
		out = append(out, src[last:e.off]...)
		out = append(out, e.text...)
		last = e.off
	}
	out = append(out, src[last:]...)
	return out
}

func writeText(w io.Writer, rep auditReport) {
	for _, r := range rep.Rows {
		fmt.Fprintf(w, "%s:%d:%d\t%s\t%s\t%s\n", r.File, r.Line, r.Column, r.LiteralType, strings.Join(r.Keys, ", "), r.Kind)
	}
	fmt.Fprintf(os.Stderr, "违规行 %d，字面量 %d，文件 %d；未纳入位置参数式 %d\n", rep.ViolationLines, rep.ViolationLiterals, rep.FilesWithIssues, rep.UnkeyedSkipped)
}

func writeCSV(w io.Writer, rep auditReport) {
	cw := csv.NewWriter(w)
	_ = cw.Write([]string{
		"file",
		"line",
		"column",
		"literal_line",
		"literal_column",
		"literal_type",
		"keys",
		"kind",
		"scope",
		"source",
	})
	for _, r := range rep.Rows {
		_ = cw.Write([]string{
			r.File,
			strconv.Itoa(r.Line),
			strconv.Itoa(r.Column),
			strconv.Itoa(r.LiteralLine),
			strconv.Itoa(r.LiteralColumn),
			r.LiteralType,
			strings.Join(r.Keys, ", "),
			r.Kind,
			r.Scope,
			r.Source,
		})
	}
	cw.Flush()
	fmt.Fprintf(os.Stderr, "违规行 %d，字面量 %d，文件 %d；未纳入位置参数式 %d\n", rep.ViolationLines, rep.ViolationLiterals, rep.FilesWithIssues, rep.UnkeyedSkipped)
}

func writeMarkdown(w io.Writer, rep auditReport) {
	fmt.Fprintln(w, "# 结构体 / Map 键值初始化格式清单")
	fmt.Fprintln(w)
	fmt.Fprintf(w, "- 生成时间：%s\n", rep.GeneratedAt)
	fmt.Fprintf(w, "- 扫描根目录：`%s`\n", rep.Root)
	fmt.Fprintln(w, "- 判定口径：带键的复合字面量（结构体字段或 map 键值）中，同一物理行出现 **2 个及以上** `key: value`。")
	fmt.Fprintf(w, "- 未纳入：位置参数式结构体字面量 `T{a, b}` 默认不统计（本次跳过 %d 处），可用 `-unkeyed` 纳入。\n\n", rep.UnkeyedSkipped)

	fmt.Fprintln(w, "## 总览")
	fmt.Fprintln(w)
	fmt.Fprintln(w, "| 指标 | 数量 |")
	fmt.Fprintln(w, "|---|---:|")
	fmt.Fprintf(w, "| 违规行 | %d |\n", rep.ViolationLines)
	fmt.Fprintf(w, "| 违规字面量 | %d |\n", rep.ViolationLiterals)
	fmt.Fprintf(w, "| 涉及文件 | %d |\n", rep.FilesWithIssues)
	fmt.Fprintf(w, "| 整行单行字面量 | %d |\n", rep.SingleLineLiterals)
	fmt.Fprintf(w, "| 多行字面量（含挤压行） | %d |\n", rep.PackedLineLiterals)
	fmt.Fprintf(w, "| 生产代码违规行 | %d |\n", rep.ProdLines)
	fmt.Fprintf(w, "| 测试代码违规行 | %d |\n", rep.TestLines)
	fmt.Fprintf(w, "| 解析失败文件 | %d |\n\n", rep.ParseErrors)

	type dirStat struct {
		dir  string
		rows int
		lits int
	}
	dirRows := make(map[string]int)
	dirLits := make(map[string]bool)
	for _, r := range rep.Rows {
		dir := filepath.ToSlash(filepath.Dir(r.File))
		dirRows[dir]++
		dirLits[dir+"|"+r.File+"|"+strconv.Itoa(r.LiteralLine)+"|"+strconv.Itoa(r.LiteralColumn)] = true
	}
	var stats []dirStat
	for dir, count := range dirRows {
		lits := 0
		prefix := dir + "|"
		for key := range dirLits {
			if strings.HasPrefix(key, prefix) {
				lits++
			}
		}
		stats = append(stats, dirStat{
			dir:  dir,
			rows: count,
			lits: lits,
		})
	}
	sort.Slice(stats, func(i, j int) bool {
		if stats[i].rows != stats[j].rows {
			return stats[i].rows > stats[j].rows
		}
		return stats[i].dir < stats[j].dir
	})
	fmt.Fprintln(w, "## 按目录统计")
	fmt.Fprintln(w)
	fmt.Fprintln(w, "| 目录 | 违规行 | 字面量 |")
	fmt.Fprintln(w, "|---|---:|---:|")
	for _, s := range stats {
		fmt.Fprintf(w, "| `%s` | %d | %d |\n", markdownCell(s.dir), s.rows, s.lits)
	}
	fmt.Fprintln(w)
	fmt.Fprintln(w, "## 清单")
	fmt.Fprintln(w)

	byFile := make(map[string][]violationRow)
	var fileOrder []string
	for _, r := range rep.Rows {
		if _, ok := byFile[r.File]; !ok {
			fileOrder = append(fileOrder, r.File)
		}
		byFile[r.File] = append(byFile[r.File], r)
	}
	sort.Strings(fileOrder)
	for _, file := range fileOrder {
		fileRows := byFile[file]
		litSet := make(map[string]bool)
		for _, r := range fileRows {
			litSet[strconv.Itoa(r.LiteralLine)+":"+strconv.Itoa(r.LiteralColumn)] = true
		}
		fmt.Fprintf(w, "### `%s` — %d 行 / %d 处\n\n", file, len(fileRows), len(litSet))
		for _, r := range fileRows {
			loc := fmt.Sprintf("L%d", r.Line)
			if r.Kind == "packed_line" && r.LiteralLine != r.Line {
				loc = fmt.Sprintf("L%d（字面量起于 L%d）", r.Line, r.LiteralLine)
			}
			label := "单行字面量"
			if r.Kind == "packed_line" {
				label = "多行字面量挤压行"
			}
			fmt.Fprintf(w, "- `%s` `%s{%s}` — %s\n", loc, r.LiteralType, strings.Join(r.Keys, ", "), label)
		}
		fmt.Fprintln(w)
	}
}

func markdownCell(text string) string {
	text = strings.ReplaceAll(text, "|", "\\|")
	text = strings.ReplaceAll(text, "\n", " ")
	return text
}
