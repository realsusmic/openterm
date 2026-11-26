//! Application menus in the window title bar.

use super::{Act, OpenTerm, SettingsTab};
use crate::editor::EditorCommand;
use crate::settings::ThemeMode;
use crate::theme::*;
use egui::{vec2, Ui, ViewportCommand};

const MENUS: [&str; 8] = [
    "File",
    "Edit",
    "Selection",
    "View",
    "Go",
    "Run",
    "Terminal",
    "Help",
];

pub(super) fn width(ui: &Ui) -> f32 {
    MENUS
        .iter()
        .map(|label| {
            ui.painter()
                .layout_no_wrap((*label).into(), sans(12.0), fg())
                .size()
                .x
                + 20.0
        })
        .sum()
}

pub(super) fn show(ui: &mut Ui, app: &mut OpenTerm, acts: &mut Vec<Act>, compact: bool) {
    egui::menu::bar(ui, |ui| {
        ui.spacing_mut().button_padding = vec2(8.0, 5.0);
        ui.spacing_mut().item_spacing.x = 4.0;
        if compact {
            ui.menu_button(egui::RichText::new("Menu").font(sans(12.0)), |ui| {
                for label in MENUS {
                    ui.menu_button(label, |ui| contents(ui, label, app, acts));
                }
            });
        } else {
            for label in MENUS {
                ui.menu_button(egui::RichText::new(label).font(sans(12.0)), |ui| {
                    contents(ui, label, app, acts);
                });
            }
        }
    });
}

fn action(ui: &mut Ui, label: &str, act: Act, acts: &mut Vec<Act>) {
    if ui.button(label).clicked() {
        acts.push(act);
        ui.close_menu();
    }
}

fn editor_action(ui: &mut Ui, label: &str, command: EditorCommand, app: &mut OpenTerm) {
    if ui
        .add_enabled(app.editor.has_editable_file(), egui::Button::new(label))
        .clicked()
    {
        app.editor.menu_command(command);
        app.show_editor = true;
        if app.settings_tab == SettingsTab::Active {
            app.settings_tab = SettingsTab::Background;
        }
        ui.close_menu();
    }
}

fn close_tab(ui: &mut Ui, app: &OpenTerm, acts: &mut Vec<Act>) {
    if app.settings_tab == SettingsTab::Active {
        action(ui, "Close tab", Act::CloseSettings, acts);
    } else if let Some(session) = app.active_session() {
        action(ui, "Close tab", Act::Close(session.id), acts);
    } else {
        ui.add_enabled(false, egui::Button::new("Close tab"));
    }
}

fn contents(ui: &mut Ui, menu: &str, app: &mut OpenTerm, acts: &mut Vec<Act>) {
    ui.set_min_width(190.0);
    match menu {
        "File" => {
            action(ui, "New terminal", Act::NewTab, acts);
            action(ui, "Add connection…", Act::OpenModal, acts);
            editor_action(ui, "Save file", EditorCommand::Save, app);
            ui.separator();
            action(ui, "Settings", Act::OpenSettings, acts);
            close_tab(ui, app, acts);
            ui.separator();
            if ui.button("Exit").clicked() {
                ui.ctx().send_viewport_cmd(ViewportCommand::Close);
                ui.close_menu();
            }
        }
        "Edit" => {
            for (label, command) in [
                ("Undo", EditorCommand::Undo),
                ("Redo", EditorCommand::Redo),
                ("Cut", EditorCommand::Cut),
                ("Copy", EditorCommand::Copy),
                ("Paste", EditorCommand::Paste),
            ] {
                editor_action(ui, label, command, app);
            }
            ui.separator();
            action(ui, "Settings", Act::OpenSettings, acts);
        }
        "Selection" => {
            editor_action(ui, "Select all in editor", EditorCommand::SelectAll, app);
        }
        "View" => {
            if ui.checkbox(&mut app.show_editor, "Editor pane").changed() {
                ui.close_menu();
            }
            action(ui, "Settings", Act::OpenSettings, acts);
            ui.separator();
            for (label, mode) in [
                ("Dark theme", ThemeMode::Dark),
                ("Light theme", ThemeMode::Light),
            ] {
                if ui
                    .selectable_label(app.settings.theme == mode, label)
                    .clicked()
                {
                    acts.push(Act::SetTheme(mode));
                    ui.close_menu();
                }
            }
            ui.separator();
            let label = if app.window_maximized {
                "Restore window"
            } else {
                "Maximize window"
            };
            if ui.button(label).clicked() {
                app.window_maximized = !app.window_maximized;
                ui.ctx()
                    .send_viewport_cmd(ViewportCommand::Maximized(app.window_maximized));
                ui.close_menu();
            }
        }
        "Go" => {
            for device in &app.devices {
                if ui
                    .selectable_label(app.selected == device.id, &device.label)
                    .clicked()
                {
                    acts.push(Act::SelectDevice(device.id.clone()));
                    ui.close_menu();
                }
            }
            ui.separator();
            if let Some(session) = app
                .active_session()
                .filter(|session| session.remote_tree.is_some())
            {
                action(ui, "Parent folder", Act::RemoteUp(session.id), acts);
                action(ui, "Refresh files", Act::RemoteRefresh(session.id), acts);
            } else {
                action(ui, "Parent folder", Act::RootUp, acts);
                action(ui, "Refresh files", Act::RefreshTree, acts);
            }
        }
        "Run" => {
            let connected = app
                .active_session()
                .is_some_and(|session| session.backend.is_some());
            if ui
                .add_enabled(connected, egui::Button::new("Show system info"))
                .clicked()
            {
                acts.push(Act::Info);
                ui.close_menu();
            }
            action(ui, "Open session on selected device", Act::NewTab, acts);
        }
        "Terminal" => {
            action(ui, "New terminal", Act::NewTab, acts);
            ui.menu_button("New local terminal", |ui| {
                for &terminal in &app.available_terminals {
                    action(ui, terminal.label(), Act::NewTerminal(terminal), acts);
                }
            });
            close_tab(ui, app, acts);
            ui.separator();
            for session in app
                .sessions
                .iter()
                .filter(|session| session.device == app.selected)
            {
                if ui
                    .selectable_label(
                        app.active == Some(session.id) && app.settings_tab != SettingsTab::Active,
                        &session.label,
                    )
                    .clicked()
                {
                    acts.push(Act::Activate(session.id));
                    ui.close_menu();
                }
            }
        }
        "Help" => {
            for (label, path) in [
                ("OpenTerm on GitHub", ""),
                ("Report an issue", "/issues"),
                ("Downloads", "/releases"),
            ] {
                if ui.button(label).clicked() {
                    ui.ctx().open_url(egui::OpenUrl::new_tab(format!(
                        "https://github.com/realsusmic/openterm{path}"
                    )));
                    ui.close_menu();
                }
            }
        }
        _ => unreachable!("unknown application menu"),
    }
}
