use nsh_core::prelude::*;

// The module exports no JS functions. Only the Console registers the view.
#[native_module("morph-canvas")]
fn native(_registry: &mut Registry) {}

#[cfg(target_os = "ios")]
#[native_components(ios)]
fn components(components: &nsh_platform_ios::Components) {
    components.register(
        "morph/Canvas",
        std::rc::Rc::new(|parent| Box::new(ios::Canvas::new(parent))),
    );
}

#[cfg(target_os = "ios")]
mod ios {
    use nsh_engine::{Bundle, HostChannel, parse_capabilities};
    use nsh_platform_ios::{ComponentContext, NativeComponent, Surface, SurfaceOptions};
    use objc2::MainThreadMarker;
    use objc2_core_foundation::CGRect;
    use objc2_ui_kit::UIView;
    use serde_json::Value;
    use std::time::Duration;

    const GRANT: &str = r#"{"host":["canvas.message"]}"#;

    pub struct Canvas {
        surface: Surface,
        host: HostChannel,
    }

    impl Canvas {
        pub fn new(parent: ComponentContext) -> Self {
            let mut options = SurfaceOptions::default();
            options.support_dir = None;
            options.limits.memory_bytes = 64 << 20;
            options.limits.max_nodes = 20000;
            options.limits.load_budget = Duration::from_secs(3);
            options.limits.call_budget = Duration::from_secs(1);
            options.granted = Some(parse_capabilities(GRANT).expect("canvas capabilities"));
            let host = options.host.clone();
            host.handle("canvas.message", move |req| {
                if let Some(raw) = req.data().as_str().filter(|s| s.len() <= 64 * 1024) {
                    parent.emit("message", Value::String(raw.to_owned()));
                }
                req.resolve(Value::Null);
            });
            let mtm = MainThreadMarker::new().expect("UIKit main thread");
            let surface = Surface::new(mtm, Bundle::source(String::new()), CGRect::ZERO, options)
                .expect("create Canvas surface");
            Self { surface, host }
        }
    }

    impl NativeComponent for Canvas {
        fn view(&self) -> &UIView {
            self.surface.view()
        }

        fn set_prop(&mut self, name: &str, value: Option<&Value>) {
            if name != "source" {
                return;
            }
            let code = value
                .and_then(Value::as_str)
                .filter(|s| s.len() <= 4 << 20)
                .unwrap_or_default();
            let mut bundle = Bundle::source(code.to_owned());
            bundle.policy.declared = Some(parse_capabilities(GRANT).expect("canvas capabilities"));
            self.surface.reload(bundle);
        }

        fn command(&mut self, name: &str, args: &Value) {
            if name == "message" && args.is_string() {
                let _ = self.host.send("canvas.message", args.clone());
            }
        }
    }
}
