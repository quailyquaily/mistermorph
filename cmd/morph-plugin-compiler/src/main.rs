// Compile a single module from stdin. Never resolve plugin imports, read a
// project configuration, install dependencies or run plugin build scripts.
use oxc::{allocator::Allocator, parser::Parser, span::SourceType};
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
    // Check import specifiers before compilation so unsupported imports
    // fail during installation rather than leaving a blank client view.
    let arena = Allocator::default();
    let parsed = Parser::new(&arena, &source, SourceType::tsx()).parse();
    let imports = parsed.module_record;
    if !imports.dynamic_imports.is_empty() {
        return Err("Dynamic imports are unavailable in native Canvas pages".into());
    }
    for module in imports.requested_modules.keys() {
        if !matches!(module.as_str(), "nsh" | "nsh/base") {
            return Err(format!(
                "Unsupported Canvas import {module}. Use a single TSX module with nsh or nsh/base."
            ));
        }
    }
    let js = nsh_bundler::compile_module("Page.tsx", &source, &[])?;
    print!("{js}");
    Ok(())
}
