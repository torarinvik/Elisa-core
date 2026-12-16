package unparse

import (
	"elisacore/src/ast"
	"elisacore/src/lexer"
	"strconv"
	"strings"
)

func (f *formatter) writeDecl(level int, decl ast.Decl) {
	if decl == nil {
		return
	}
	switch n := decl.(type) {
	case *ast.PermissionDecl:
		f.writeLine(level, "permission "+n.Name+":")
		if len(n.Members) == 0 {
			f.writeLine(level+1, "pass")
			return
		}
		for _, member := range n.Members {
			f.writeLine(level+1, member)
		}
	case *ast.NamespaceDecl:
		keyword := "namespace"
		if n.Module {
			keyword = "module"
		}
		if n.Const && n.Module {
			keyword = "const module"
		}
		// An `extend Foo:` block printed as `module Foo:` is a SECOND declaration of Foo,
		// which the analyzer rejects ("module %q is already declared") -- the formatter was
		// rewriting a valid file into one neither compiler accepts.
		if n.Extend {
			keyword = "extend"
		}
		// Namespaces are joined with "." internally; `::` is the only spelling that parses.
		f.writeLine(level, keyword+" "+ast.ModulePathSpelling(n.Name)+":")
		// Members carrying an explicit visibility print under a `public:` / `private:`
		// section (one section per run of equally-marked members, its members one level
		// deeper); unmarked members print bare. Dropping the sections silently changed
		// every private member into a public one.
		section := ""
		for i, nested := range n.Decls {
			memberVisibility := ""
			if f.visibility != nil {
				memberVisibility = f.visibility[nested]
			}
			if i > 0 && !(n.Const && n.Module) {
				f.blankLine()
			}
			memberLevel := level + 1
			if memberVisibility != section {
				section = memberVisibility
				if section != "" {
					f.writeLine(level+1, section+":")
				}
			}
			if section != "" {
				memberLevel = level + 2
			}
			if n.Const && n.Module {
				if constant, ok := nested.(*ast.ConstDecl); ok {
					f.writeConstModuleMember(memberLevel, constant)
					continue
				}
			}
			f.writeDecl(memberLevel, nested)
		}
	case *ast.UsingDecl:
		// Module paths print with `::`; a selective import keeps its member, an alias its `as`.
		line := "using " + ast.ModulePathSpelling(n.Name)
		if n.Member != "" {
			line += "::" + n.Member
		}
		if n.Alias != "" {
			line += " as " + n.Alias
		}
		f.writeLine(level, line)
	case *ast.ImportDecl:
		f.writeLine(level, "from "+ast.ModulePathSpelling(n.Module)+" import "+strings.Join(n.Names, ", "))
	case *ast.ConstDecl:
		line := "const " + n.Name
		if n.Type != nil {
			line += ": " + formatTypeExpr(n.Type)
		}
		line += " = " + formatExpr(n.Value)
		f.writePrefixedMultiline(level, "", line)
	case *ast.TokenSetDecl:
		line := "tokenset " + n.Name
		if n.ElemType != nil {
			line += ": " + formatTypeExpr(n.ElemType)
		}
		line += " = " + formatTokenSetValue(n)
		f.writePrefixedMultiline(level, "", line)
	case *ast.CharsetDecl:
		parts := make([]string, 0, len(n.Terms))
		for _, term := range n.Terms {
			parts = append(parts, formatLexerCharClassTerm(term))
		}
		f.writeLine(level, "charset "+n.Name+" = "+strings.Join(parts, " | "))
	case *ast.KeywordMapDecl:
		line := "keywordmap " + n.Name + ": " + formatTypeExpr(n.InputType) + " -> " + formatTypeExpr(n.ReturnType) + ":"
		f.writeLine(level, line)
		for _, entry := range n.Entries {
			f.writeLine(level+1, strconv.Quote(entry.Text)+" => "+formatExpr(entry.Value))
		}
		f.writeLine(level+1, "_ => "+formatExpr(n.Fallback))
	case *ast.LayoutDecl:
		header := "struct " + n.Name + " layout(guest"
		if n.Size > 0 {
			header += ", size: " + strconv.FormatInt(n.Size, 10)
		}
		f.writeLine(level, header+"):")
		for _, field := range n.Fields {
			line := field.Name + ": " + field.Type + " at " + strconv.FormatInt(field.Offset, 10)
			if field.RequiresSizeAtLeast > 0 {
				line += " requires size >= " + strconv.FormatInt(field.RequiresSizeAtLeast, 10)
			}
			f.writeLine(level+1, line)
		}
	case *ast.ConstEnumDecl:
		f.writeLine(level, "const enum "+n.Name+" of "+formatTypeExpr(n.Storage)+":")
		for _, member := range n.Members {
			line := member.Name
			if member.Value != nil {
				line += " = " + formatExpr(member.Value)
			}
			f.writeLine(level+1, line)
		}
	case *ast.ErrorDecl:
		f.writeLine(level, "error "+n.Name+":")
		for _, tag := range n.Tags {
			line := tag.Name
			if len(tag.Payload) != 0 {
				parts := make([]string, 0, len(tag.Payload))
				for _, payload := range tag.Payload {
					// An unnamed payload (`Number(i64)`) prints its type alone, as an enum
					// variant's does; `Number(: i64)` would not parse back.
					if payload.Name == "" {
						parts = append(parts, formatTypeExpr(payload.Type))
					} else {
						parts = append(parts, payload.Name+": "+formatTypeExpr(payload.Type))
					}
				}
				line += "(" + strings.Join(parts, ", ") + ")"
			}
			f.writeLine(level+1, line)
		}
	case *ast.AliasDecl:
		parts := make([]string, 0, len(n.Refs))
		for _, ref := range n.Refs {
			parts = append(parts, formatPermissionRef(ref))
		}
		f.writeLine(level, "alias "+n.Name+" = "+strings.Join(parts, ", "))
	case *ast.GlobalRegionDecl:
		f.writeLine(level, "global region "+n.Name)
	case *ast.GlobalDecl:
		line := "global "
		if n.Mutable {
			line += "mutable "
		}
		line += n.Name + ": " + formatTypeExpr(n.Type)
		if n.Value != nil {
			line += " = " + formatExpr(n.Value)
		}
		f.writePrefixedMultiline(level, "", line)
	case *ast.EnumDecl:
		f.writeAnnotations(level, n.Annotations)
		header := ""
		if n.Packed {
			header += "packed "
		}
		header += "enum " + n.Name
		if n.Parent != "" {
			header += " is " + ast.ModulePathSpelling(n.Parent) // sealed refinement (docs/77)
		}
		if n.LayoutSet {
			opts := make([]string, 0, 3)
			switch n.Layout {
			case ast.StructLayoutAOS:
				opts = append(opts, "aos")
			case ast.StructLayoutSOA:
				opts = append(opts, "soa")
			case ast.StructLayoutC:
				opts = append(opts, "c")
			case ast.StructLayoutPacked:
				opts = append(opts, "packed")
			}
			if n.LayoutSparse {
				opts = append(opts, "sparse")
			}
			if n.IndexWidth != "" {
				opts = append(opts, "handle: "+n.IndexWidth) // canonical key (docs/82)
			}
			header += " layout(" + strings.Join(opts, ", ") + ")"
		}
		if n.StoreRegion != "" {
			header += " @" + n.StoreRegion
		}
		header += ":"
		f.writeLine(level, header)
		if len(n.Common) > 0 {
			f.writeLine(level+1, "common:")
			for _, field := range n.Common {
				f.writeField(level+2, field)
			}
		}
		for _, variant := range n.Variants {
			f.writeLine(level+1, formatEnumVariantDecl(variant))
		}
		if len(n.Common) == 0 && len(n.Variants) == 0 {
			f.writeLine(level+1, "pass") // abstract root that only gathers sub-categories
		}
	case *ast.GrammarDecl, *ast.GrammarEnvDecl, *ast.LexerDecl:
		f.writeGrammarDecl(level, decl)
	case *ast.StructDecl:
		f.writeAnnotations(level, n.Annotations)
		header := ""
		if n.Affine {
			header += "affine "
		}
		header += "struct " + n.Name
		if n.RegionOwner != "" {
			header += formatGenericParams(n.GenericParams, n.TypeParams, nil, nil)
		} else {
			header += formatGenericParams(n.GenericParams, n.TypeParams, n.RegionParams, nil)
		}
		if n.RegionOwner != "" {
			header += " in " + n.RegionOwner
		}
		header += formatAggregateStateSuffix(n.HasStateParam, n.StateParamCount)
		switch n.Layout {
		case ast.StructLayoutAOS:
			header += " layout(aos)"
		case ast.StructLayoutSOA:
			header += " layout(soa)"
		case ast.StructLayoutC:
			header += " layout(c)"
		case ast.StructLayoutPacked:
			header += " layout(packed)"
		}
		header += ":"
		f.writeLine(level, header)
		for _, field := range n.Fields {
			f.writeField(level+1, field)
		}
	case *ast.StoreDecl:
		f.writeAnnotations(level, n.Annotations)
		f.writeLine(level, "struct "+n.Name+" layout(soa):")
		for _, field := range n.Fields {
			f.writeField(level+1, field)
		}
	case *ast.InterfaceDecl:
		keyword := "protocol"
		if n.IsEffect {
			keyword = "effect"
		}
		header := keyword + " " + n.Name + formatGenericParams(n.GenericParams, nil, nil, nil) + ":"
		if !n.IsEffect && len(n.Bases) != 0 {
			bases := make([]string, 0, len(n.Bases))
			for _, base := range n.Bases {
				bases = append(bases, ast.ModulePathSpelling(base))
			}
			header = "protocol " + n.Name + " is " + strings.Join(bases, ", ") + ":"
		}
		f.writeLine(level, header)
		for _, member := range n.Members {
			switch m := member.(type) {
			case *ast.AssociatedTypeDecl:
				if m.DefaultType != nil {
					f.writeLine(level+1, "type "+m.Name+" = "+formatTypeExpr(m.DefaultType))
				} else {
					f.writeLine(level+1, "type "+m.Name)
				}
			case *ast.ExternFuncDecl:
				f.writeLine(level+1, formatImplMethodHeader(m.Name, m.GenericParams, m.TypeParams, m.RegionParams, m.PermissionParams, m.Params, m.ReturnType, m.Permissions, m.Ensures, m.Variadic)+formatBoundaryFrames(m.Changes, m.Preserves)+formatBoundaryFulfills(m.Fulfills))
				f.writeBoundaryContracts(level+2, m.Requires, m.EnsureValues)
			case *ast.FuncDecl:
				if m.IsLaw {
					f.writeLaw(level+1, m)
					continue
				}
				// Default method: signature line + body.
				f.writeLine(level+1, formatImplMethodHeader(m.Name, m.GenericParams, m.TypeParams, m.RegionParams, m.PermissionParams, m.Params, m.ReturnType, m.Permissions, m.Ensures, m.Variadic)+formatBoundaryFrames(m.Changes, m.Preserves)+formatBoundaryFulfills(m.Fulfills)+":")
				f.writeBoundaryContracts(level+2, m.Requires, m.EnsureValues)
				for _, stmt := range m.Body {
					f.writeStmt(level+2, stmt)
				}
			}
		}
	case *ast.ImplDecl:
		if n.IsHandler {
			mode := ""
			if n.HandlerStatic {
				mode += "static "
			}
			header := "handler " + mode + n.HandlerName + formatGenericParams(n.GenericParams, nil, nil, nil) + "(" + formatExplicitParamList(n.HandlerParams, false) + ") for " + formatTypeExpr(n.HandlerEffect) + ":"
			f.writeLine(level, header)
			for _, member := range n.Members {
				switch m := member.(type) {
				case *ast.FuncDecl:
					f.writeAnnotations(level+1, m.Annotations)
					params := m.Params
					if len(params) >= len(n.HandlerParams) {
						params = params[len(n.HandlerParams):]
					}
					own := len(n.GenericParams)
					line := formatFuncHeader(m.Name, m.GenericParams[min(own, len(m.GenericParams)):], m.TypeParams[min(own, len(m.TypeParams)):], m.RegionParams, m.PermissionParams, params, m.ReturnType, m.Permissions, m.Ensures, m.Variadic)
					f.writeLine(level+1, line)
					for _, stmt := range m.Body {
						f.writeStmt(level+2, stmt)
					}
				case *ast.ExternFuncDecl:
					f.writeAnnotations(level+1, m.Annotations)
					params := m.Params
					if len(params) >= len(n.HandlerParams) {
						params = params[len(n.HandlerParams):]
					}
					f.writeLine(level+1, formatImplMethodHeader(m.Name, m.GenericParams, m.TypeParams, m.RegionParams, m.PermissionParams, params, m.ReturnType, m.Permissions, m.Ensures, m.Variadic))
				}
			}
			return
		}
		f.writeAnnotations(level, n.Annotations)
		header := ""
		implParams := formatGenericParams(n.GenericParams, nil, nil, nil)
		if n.IsExtension() {
			header = "impl" + implParams + " " + formatTypeExpr(n.ForType) + ":"
		} else {
			protocol := ast.ModulePathSpelling(n.InterfaceName)
			if len(n.InterfaceArgs) != 0 {
				protocol = formatTypeExpr(&ast.GenericType{Name: n.InterfaceName, Spelling: protocol, Args: n.InterfaceArgs})
			}
			header = "impl" + implParams + " " + protocol + " for " + formatTypeExpr(n.ForType) + ":"
		}
		f.writeLine(level, header)
		for _, member := range n.Members {
			switch m := member.(type) {
			case *ast.ImplAssociatedTypeDecl:
				f.writeLine(level+1, "type "+m.Name+" = "+formatTypeExpr(m.Type))
			case *ast.FuncDecl:
				f.writeAnnotations(level+1, m.Annotations)
				header := formatFuncHeader(m.Name, m.GenericParams, m.TypeParams, m.RegionParams, m.PermissionParams, m.Params, m.ReturnType, m.Permissions, m.Ensures, m.Variadic)
				if m.Override {
					header = "override " + header
				}
				f.writeLine(level+1, header)
				for _, stmt := range m.Body {
					f.writeStmt(level+2, stmt)
				}
			case *ast.ExternFuncDecl:
				f.writeAnnotations(level+1, m.Annotations)
				header := formatImplMethodHeader(m.Name, m.GenericParams, m.TypeParams, m.RegionParams, m.PermissionParams, m.Params, m.ReturnType, m.Permissions, m.Ensures, m.Variadic) + formatBoundaryFrames(m.Changes, m.Preserves) + formatBoundaryFulfills(m.Fulfills)
				if m.Override {
					header = "override " + header
				}
				f.writeLine(level+1, header)
				f.writeBoundaryContracts(level+2, m.Requires, m.EnsureValues)
			}
		}
	case *ast.FuncDecl:
		if n.IsContract {
			f.writeNamedContract(level, n)
			return
		}
		if n.IsLaw {
			f.writeLaw(level, n)
			return
		}
		f.writeAnnotations(level, n.Annotations)
		header := formatFuncHeader(n.Name, n.GenericParams, n.TypeParams, n.RegionParams, n.PermissionParams, n.Params, n.ReturnType, n.Permissions, n.Ensures, n.Variadic)
		if n.Static {
			header = "static " + header
		}
		f.writeLine(level, header)
		for _, stmt := range n.Body {
			f.writeStmt(level+1, stmt)
		}
	case *ast.ExternFuncDecl:
		f.writeAnnotations(level, n.Annotations)
		header := formatExternFuncHeader(n.Name, n.GenericParams, n.TypeParams, n.RegionParams, n.PermissionParams, n.Params, n.ReturnType, n.Permissions, nil, n.Variadic)
		header += formatBoundaryValueContracts(n.Requires, n.Uses, n.EnsureValues)
		header += formatEnsuresClauses(n.Ensures)
		header += formatBoundaryFrames(n.Changes, n.Preserves)
		header += formatBoundaryFulfills(n.Fulfills)
		f.writeLine(level, header)
	case *ast.ExternVarDecl:
		f.writeAnnotations(level, n.Annotations)
		f.writeLine(level, "extern "+n.Name+": "+formatTypeExpr(n.Type))
	case *ast.ExternTypeDecl:
		f.writeAnnotations(level, n.Annotations)
		f.writeLine(level, "extern "+n.Name)
	case *ast.TypeAliasDecl:
		f.writeLine(level, "type "+n.Name+" = "+formatTypeExpr(n.Target))
	case *ast.ExportTypeDecl:
		f.writeLine(level, "export type "+formatTypeExpr(n.ExportedType)+" as "+n.Alias)
	case *ast.ExportFuncDecl:
		f.writeAnnotations(level, n.Annotations)
		f.writeLine(level, formatExportFuncHeader(n))
	case *ast.ExportGlobalDecl:
		line := "export global " + formatExportTargetName(n.TargetName)
		// Suppress the `as` clause when the alias is the parser's default (the
		// target's last segment) so the output round-trips without a redundant
		// alias; emit it only for an alias that actually renames the target.
		defaultAlias := n.TargetName
		if idx := strings.LastIndex(defaultAlias, "."); idx >= 0 {
			defaultAlias = defaultAlias[idx+1:]
		}
		if n.Alias != "" && n.Alias != defaultAlias {
			line += " as " + n.Alias
		}
		f.writeLine(level, line)
	case *ast.StaticIfDecl:
		f.writeLine(level, "static if "+formatExpr(n.Cond)+":")
		for _, nested := range n.Then {
			f.writeDecl(level+1, nested)
		}
		for _, elif := range n.Elifs {
			f.writeLine(level, "static elif "+formatExpr(elif.Cond)+":")
			for _, nested := range elif.Body {
				f.writeDecl(level+1, nested)
			}
		}
		if len(n.Else) > 0 {
			f.writeLine(level, "static else:")
			for _, nested := range n.Else {
				f.writeDecl(level+1, nested)
			}
		}
	case *ast.StaticAssertDecl:
		if n.Cond == nil {
			f.writePrefixedMultiline(level, "", "static error("+formatExpr(n.Message)+")")
		} else if n.Message != nil {
			f.writePrefixedMultiline(level, "", "static assert "+formatExpr(n.Cond)+", "+formatExpr(n.Message))
		} else {
			f.writePrefixedMultiline(level, "", "static assert "+formatExpr(n.Cond))
		}
	case *ast.StaticAssertBlockDecl:
		f.writeLine(level, "static assert:")
		for _, item := range n.Assertions {
			if item.Message != nil {
				f.writePrefixedMultiline(level+1, "", formatExpr(item.Cond)+", "+formatExpr(item.Message))
			} else {
				f.writePrefixedMultiline(level+1, "", formatExpr(item.Cond))
			}
		}
	case *ast.StaticGenerateDecl:
		f.writeLine(level, "static generate:")
		for _, stmt := range n.Body {
			f.writeStaticGenerateStmt(level+1, stmt)
		}
	}
}

func (f *formatter) writeConstModuleMember(level int, n *ast.ConstDecl) {
	line := n.Name
	if n.Type != nil {
		line += ": " + formatTypeExpr(n.Type)
	}
	line += " = " + formatExpr(n.Value)
	f.writePrefixedMultiline(level, "", line)
}

func (f *formatter) writeStaticGenerateStmt(level int, stmt ast.StaticGenerateStmt) {
	switch n := stmt.(type) {
	case *ast.StaticGenerateEmitDecl:
		f.writeLine(level, "emit "+formatStaticGenerateTokens(n.Tokens))
	case *ast.StaticGenerateForDecl:
		header := "for " + n.Name + " in " + formatExpr(n.Source)
		if n.Filter != nil {
			header += " where " + formatExpr(n.Filter)
		}
		f.writeLine(level, header+":")
		for _, inner := range n.Body {
			f.writeStaticGenerateStmt(level+1, inner)
		}
	case *ast.StaticGenerateIfDecl:
		f.writeLine(level, "if "+formatExpr(n.Cond)+":")
		for _, inner := range n.Then {
			f.writeStaticGenerateStmt(level+1, inner)
		}
		for _, elif := range n.Elifs {
			f.writeLine(level, "elif "+formatExpr(elif.Cond)+":")
			for _, inner := range elif.Body {
				f.writeStaticGenerateStmt(level+1, inner)
			}
		}
		if len(n.Else) != 0 {
			f.writeLine(level, "else:")
			for _, inner := range n.Else {
				f.writeStaticGenerateStmt(level+1, inner)
			}
		}
	}
}

func formatStaticGenerateTokens(tokens []lexer.Token) string {
	parts := make([]string, 0, len(tokens))
	for _, tok := range tokens {
		if tok.Kind == lexer.TOKEN_NEWLINE || tok.Kind == lexer.TOKEN_INDENT || tok.Kind == lexer.TOKEN_DEDENT {
			continue
		}
		if tok.Text != "" {
			parts = append(parts, tok.Text)
		} else {
			parts = append(parts, lexer.TokenName(tok.Kind))
		}
	}
	return strings.Join(parts, " ")
}
