// Compile a single module from stdin. Never resolve plugin imports, read a
// project configuration, install dependencies or run plugin build scripts.
use oxc::{
    allocator::Allocator, parser::Parser, span::SourceType, syntax::module_record::ImportImportName,
};
use std::io::{self, Read};

fn main() -> Result<(), String> {
    let mut source = String::new();
    io::stdin()
        .take(1_048_577)
        .read_to_string(&mut source)
        .map_err(|e| e.to_string())?;
    if source.len() > 1_048_576 {
        return Err("Canvas entry exceeds 1 MiB".into());
    }
    print!("{}", compile(&source)?);
    Ok(())
}

fn compile(source: &str) -> Result<String, String> {
    // Check import specifiers before compilation so unsupported imports
    // fail during installation rather than leaving a blank client view.
    let arena = Allocator::default();
    let parsed = Parser::new(&arena, source, SourceType::tsx()).parse();
    let imports = parsed.module_record;
    if !imports.dynamic_imports.is_empty() {
        return Err("Dynamic imports are unavailable in native Canvas pages".into());
    }
    for module in imports.requested_modules.keys() {
        if !matches!(module.as_str(), "nsh" | "nsh/base" | "morph/ui") {
            return Err(format!(
                "Unsupported Canvas import {module}. Use a single TSX module with nsh, nsh/base or morph/ui."
            ));
        }
    }
    let Some(requests) = imports.requested_modules.get("morph/ui") else {
        return nsh_bundler::compile_module("Page.tsx", source, &[]);
    };
    // Link only the trusted UI module. Oxc supplies UTF-8 byte spans for the
    // declarations, so comments, strings and local aliases need no text parsing.
    let mut linked = String::from(include_str!("ui.tsx"));
    for entry in &imports.import_entries {
        if entry.module_request.name != "morph/ui" || entry.is_type {
            continue;
        }
        let ImportImportName::Name(name) = &entry.import_name else {
            return Err("Use named imports from morph/ui".into());
        };
        if !matches!(
            name.name.as_str(),
            "Button"
                | "Card"
                | "Input"
                | "Tabs"
                | "Checkbox"
                | "Progress"
                | "Empty"
                | "theme"
                | "token"
                | "playMedia"
                | "stopMedia"
        ) {
            return Err(format!("Unknown morph/ui export: {}", name.name));
        }
        linked.push_str(&format!(
            "const {} = __morphUI.{};\n",
            entry.local_name.name, name.name
        ));
    }
    let mut offset = 0;
    for request in requests {
        if !request.is_import {
            return Err("Re-exporting morph/ui is unsupported".into());
        }
        let span = request.statement_span;
        linked.push_str(&source[offset..span.start as usize]);
        linked.push(';');
        offset = span.end as usize;
    }
    linked.push_str(&source[offset..]);
    nsh_bundler::compile_module("Page.tsx", &linked, &[])
}

#[cfg(test)]
mod tests {
    use super::compile;

    #[test]
    fn links_only_named_ui_imports() {
        let js = compile(
            r#"
            // 页面
            import { Card as Panel } from "morph/ui";
            import { Button, token } from 'morph/ui';
            import { mount } from "nsh";
            mount(() => <Panel><Button label="Add" onPress={() => token("primary")} /></Panel>);
        "#,
        )
        .unwrap();
        assert!(!js.contains("morph/ui"));
        assert!(js.contains("Panel = __morphUI.Card"));
        assert!(
            !compile("import { mount } from 'nsh';")
                .unwrap()
                .contains("__morphUI")
        );
        assert!(compile("import { Unknown } from 'morph/ui';").is_err());
        assert!(compile("import { Card } from 'morph/ui'; import './file';").is_err());
    }

    #[test]
    fn compiles_showcase_canvas_page() {
        for source in [
            include_str!("../../../plugins/showcase/canvas/Page.tsx"),
            include_str!("../../../assets/schema/morph-plugin-ui.example.tsx"),
            include_str!("../../../internal/plugins/builtin/models/canvas/Page.tsx"),
            include_str!("../../../internal/plugins/builtin/image-studio/canvas/Page.tsx"),
        ] {
            let js = compile(source).unwrap();
            assert!(!js.contains("from \"morph/ui\"") && !js.contains("from 'morph/ui'"));
            assert!(js.contains("__morphUI.theme"));
            assert!(js.contains("bottom-inset"));
        }
    }
}
