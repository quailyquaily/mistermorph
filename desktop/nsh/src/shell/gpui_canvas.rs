use nsh_platform_gpui::{
    App as NshApp, AppOptions, AppView, ComponentContext, NativeComponent,
    gpui::{AnyElement, App, AppContext, Entity, FocusHandle, Focusable, IntoElement, Window},
};
use serde_json::Value;
use std::rc::Rc;

pub(super) fn register(view: &AppView) {
    view.register_component(
        "morph/Canvas",
        Rc::new(|context| {
            Box::new(Canvas {
                context,
                child: None,
                focus: None,
            })
        }),
    );
}

struct Canvas {
    context: ComponentContext,
    child: Option<Entity<AppView>>,
    focus: Option<FocusHandle>,
}

impl NativeComponent for Canvas {
    fn render(&mut self, _: &mut Window, _: &mut App) -> Option<AnyElement> {
        self.child.clone().map(|child| child.into_any_element())
    }

    fn focus_handle(&self) -> Option<FocusHandle> {
        self.focus.clone()
    }

    fn set_prop(&mut self, name: &str, value: Option<&Value>, window: &mut Window, cx: &mut App) {
        if name != "source" {
            return;
        }
        if let Some(child) = self.child.take() {
            child.read(cx).stop();
            self.focus = None;
        }
        let Some(bundle) = super::canvas::bundle(value) else {
            return;
        };
        let options = AppOptions {
            app_id: "com.mistermorph.canvas".into(),
            limits: super::canvas::limits(),
            inline_root: true,
            ..AppOptions::default()
        };
        let child = cx.new(|cx| AppView::new(options, window, cx));
        let context = self.context.clone();
        child.read(cx).host().handle("canvas.message", move |req| {
            if let Some(raw) = req.data().as_str().filter(|s| s.len() <= 64 * 1024) {
                context.emit("message", Value::String(raw.to_owned()));
            }
            req.resolve(Value::Null);
        });
        child.read(cx).load(NshApp::Js(bundle));
        self.focus = Some(child.read(cx).focus_handle(cx));
        self.child = Some(child);
    }

    fn command(&mut self, name: &str, args: &Value, _: &mut Window, cx: &mut App) {
        if name == "message"
            && args.is_string()
            && let Some(child) = &self.child
        {
            let _ = child.read(cx).host().send("canvas.message", args.clone());
        }
    }
}
