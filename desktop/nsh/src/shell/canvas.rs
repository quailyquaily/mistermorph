use nsh_engine::{Bundle, Limits, parse_capabilities};
use serde_json::Value;
use std::time::Duration;

pub(super) fn limits() -> Limits {
    Limits {
        memory_bytes: 64 << 20,
        max_nodes: 20000,
        load_budget: Duration::from_secs(3),
        call_budget: Duration::from_secs(1),
        ..Limits::default()
    }
}

pub(super) fn bundle(value: Option<&Value>) -> Option<Bundle> {
    let Some(code) = value
        .and_then(Value::as_str)
        .filter(|s| !s.is_empty() && s.len() <= 4 << 20)
    else {
        return None;
    };
    let mut bundle = Bundle::source(code.to_owned());
    let grant = parse_capabilities(r#"{"host":["canvas.message"]}"#).expect("canvas capabilities");
    bundle.policy.declared = Some(grant.clone());
    bundle.policy.granted = Some(grant);
    Some(bundle)
}
