// A separate view, VM and host channel for each plugin. Only the outer
// Console view registers this component. Children cannot embed each other.
use std::rc::Rc;

use nsh_platform_linux::{
    App, AppOptions, AppView, ComponentContext, NativeComponent, gtk4 as gtk,
};
use serde_json::Value;

pub(super) fn register(view: &AppView) {
    view.register_component(
        "morph/Canvas",
        Rc::new(|context| Box::new(Canvas::new(context))),
    );
}

struct Canvas {
    view: Rc<AppView>,
}

impl Canvas {
    fn new(context: ComponentContext) -> Self {
        let view = AppView::new(AppOptions {
            app_id: "com.mistermorph.canvas".into(),
            limits: super::canvas::limits(),
            ..AppOptions::default()
        });
        view.host().handle("canvas.message", move |req| {
            if let Some(raw) = req.data().as_str().filter(|s| s.len() <= 64 * 1024) {
                context.emit("message", Value::String(raw.to_owned()));
            }
            req.resolve(Value::Null);
        });
        Self { view }
    }
}

impl NativeComponent for Canvas {
    fn widget(&self) -> gtk::Widget {
        self.view.widget()
    }

    fn set_prop(&mut self, name: &str, value: Option<&Value>) {
        if name != "source" {
            return;
        }
        let Some(bundle) = super::canvas::bundle(value) else {
            self.view.stop();
            return;
        };
        self.view.load(App::Js(bundle));
    }

    fn command(&mut self, name: &str, args: &Value) {
        if name == "message" && args.is_string() {
            let _ = self.view.host().send("canvas.message", args.clone());
        }
    }
}

impl Drop for Canvas {
    fn drop(&mut self) {
        self.view.stop();
    }
}
