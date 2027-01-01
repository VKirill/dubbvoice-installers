#include "ui.h"
#include <stdio.h>

static GtkWidget *window, *controls, *paths, *consent, *install, *status, *bar;
static int action, busy;

static GtkWidget *label(const char *text) {
    GtkWidget *item = gtk_label_new(text);
    gtk_label_set_xalign(GTK_LABEL(item), 0);
    gtk_label_set_line_wrap(GTK_LABEL(item), TRUE);
    return item;
}

static void pack(GtkWidget *box, GtkWidget *item, int grow) {
    gtk_box_pack_start(GTK_BOX(box), item, grow, TRUE, 0);
}

static void clicked(GtkButton *button, gpointer id) {
    action = GPOINTER_TO_INT(id);
}

static GtkWidget *button(const char *name, int id) {
    GtkWidget *b = gtk_button_new_with_label(name);
    gtk_widget_set_size_request(b, -1, 44);
    g_signal_connect(b, "clicked", G_CALLBACK(clicked), GINT_TO_POINTER(id));
    return b;
}

static gboolean closing(GtkWidget *widget, GdkEvent *event, gpointer data) {
    if (!busy) action = -1;
    return TRUE;
}

static void enable_install(GtkToggleButton *toggle, gpointer data) {
    gtk_widget_set_sensitive(install, gtk_toggle_button_get_active(toggle));
}

static void reset_ui(GtkComboBox *box, gpointer data) {
    gtk_toggle_button_set_active(GTK_TOGGLE_BUTTON(consent), FALSE);
    gtk_label_set_text(GTK_LABEL(status), "Закройте игру и дождитесь завершения загрузок Steam.");
    gtk_progress_bar_set_fraction(GTK_PROGRESS_BAR(bar), 0);
}

int launch(const char *game_title, const char *subtitle, const void *image, size_t length) {
    if (!gtk_init_check(NULL, NULL)) return 0;
    window = gtk_window_new(GTK_WINDOW_TOPLEVEL);
    char win_title[256];
    snprintf(win_title, sizeof(win_title), "%s · DUBBVOICE 1.0 (Steam Deck)", game_title);
    gtk_window_set_title(GTK_WINDOW(window), win_title);
    gtk_window_set_default_size(GTK_WINDOW(window), 680, -1);
    gtk_window_set_position(GTK_WINDOW(window), GTK_WIN_POS_CENTER);
    g_signal_connect(window, "delete-event", G_CALLBACK(closing), NULL);
    gtk_widget_set_name(window, "dub");

    GtkCssProvider *style = gtk_css_provider_new();
    gtk_css_provider_load_from_data(style,
        "#dub {background: #0f131a; color: #f1f5fb; font-size: 15px;}"
        "#dub button {background: #283442; color: white; border: 0; border-radius: 8px; padding: 8px 14px; text-shadow: none;}"
        "#dub button:hover {background: #384b61;}"
        "#dub #primary {background: #f5a623; color: #121720; font-weight: bold;}"
        "#dub #primary:hover {background: #ffc65d;}"
        "#dub button:disabled {opacity: 0.53;}"
        "#dub #title {font-size: 28px; font-weight: bold;}"
        "#dub #note {color: #22d3ee; font-weight: bold;}"
        "#dub checkbutton {color: white; padding: 7px 0;}"
        "#dub #details {color: #cad3df; font-size: 14px;}"
        "#dub progress {background: #22d3ee;}", -1, NULL);
    gtk_style_context_add_provider_for_screen(gdk_screen_get_default(), GTK_STYLE_PROVIDER(style),
                                               GTK_STYLE_PROVIDER_PRIORITY_APPLICATION);
    g_object_unref(style);

    GtkWidget *box = gtk_box_new(GTK_ORIENTATION_VERTICAL, 14);
    gtk_container_set_border_width(GTK_CONTAINER(box), 24);
    gtk_container_add(GTK_CONTAINER(window), box);

    GtkWidget *header = gtk_box_new(GTK_ORIENTATION_HORIZONTAL, 18);
    pack(box, header, FALSE);
    if (image && length > 0) {
        GdkPixbufLoader *loader = gdk_pixbuf_loader_new();
        if (gdk_pixbuf_loader_write(loader, image, length, NULL) && gdk_pixbuf_loader_close(loader, NULL)) {
            GdkPixbuf *avatar = gdk_pixbuf_loader_get_pixbuf(loader);
            gtk_window_set_icon(GTK_WINDOW(window), avatar);
            GdkPixbuf *small = gdk_pixbuf_scale_simple(avatar, 96, 96, GDK_INTERP_BILINEAR);
            pack(header, gtk_image_new_from_pixbuf(small), FALSE);
            g_object_unref(small);
        }
        g_object_unref(loader);
    }

    GtkWidget *titles = gtk_box_new(GTK_ORIENTATION_VERTICAL, 4);
    pack(header, titles, TRUE);
    GtkWidget *note = label("DUBBVOICE     /     STEAM DECK · LINUX");
    gtk_widget_set_name(note, "note");
    pack(titles, note, FALSE);
    GtkWidget *title = label(game_title);
    gtk_widget_set_name(title, "title");
    pack(titles, title, FALSE);
    pack(titles, label(subtitle), FALSE);

    controls = gtk_box_new(GTK_ORIENTATION_VERTICAL, 12);
    pack(box, controls, FALSE);
    pack(controls, label("Папка игры (где находится data.vis)"), FALSE);

    GtkWidget *row = gtk_box_new(GTK_ORIENTATION_HORIZONTAL, 10);
    paths = gtk_combo_box_text_new();
    GList *cells = gtk_cell_layout_get_cells(GTK_CELL_LAYOUT(paths));
    if (cells) g_object_set(cells->data, "ellipsize", PANGO_ELLIPSIZE_MIDDLE, "width-chars", 28, NULL);
    g_list_free(cells);
    pack(row, paths, TRUE);
    pack(row, button("Выбрать…", 1), FALSE);
    pack(controls, row, FALSE);

    GtkWidget *details = label(
        "Установщик обновляет диалоги, комментарии и сюжетные ролики, не содержит оригинальных файлов игры.\n"
        "Резервная копия оригиналов автоматически сохраняется в _RuDubBackup с проверкой SHA-256.\n"
        "В настройках игры выберите английскую озвучку (EN) и русские субтитры (RU).");
    gtk_widget_set_name(details, "details");
    pack(controls, details, FALSE);

    consent = gtk_check_button_new_with_label("Принимаю условия LICENSE_FAN_DUB.txt");
    pack(controls, consent, FALSE);

    row = gtk_box_new(GTK_ORIENTATION_HORIZONTAL, 10);
    pack(row, button("Проверить", 2), FALSE);
    pack(row, button("Вернуть оригиналы", 3), TRUE);
    install = button("Установить озвучку", 4);
    gtk_widget_set_name(install, "primary");
    gtk_widget_set_sensitive(install, FALSE);
    pack(row, install, TRUE);
    pack(controls, row, FALSE);
    g_signal_connect(consent, "toggled", G_CALLBACK(enable_install), NULL);

    bar = gtk_progress_bar_new();
    pack(box, bar, FALSE);
    status = label("Укажите папку игры или проверьте автоматически найденный путь.");
    pack(box, status, FALSE);
    g_signal_connect(paths, "changed", G_CALLBACK(reset_ui), NULL);
    gtk_widget_show_all(window);
    return 1;
}

void add_path(const char *path) {
    gtk_combo_box_text_prepend_text(GTK_COMBO_BOX_TEXT(paths), path);
    gtk_combo_box_set_active(GTK_COMBO_BOX(paths), 0);
}

static void browse(void) {
    GtkWidget *dlg = gtk_dialog_new_with_buttons("Выберите папку игры с data.vis", GTK_WINDOW(window),
        GTK_DIALOG_MODAL, "Отмена", GTK_RESPONSE_CANCEL, "Выбрать", GTK_RESPONSE_ACCEPT, NULL);
    GtkWidget *chooser = gtk_file_chooser_widget_new(GTK_FILE_CHOOSER_ACTION_SELECT_FOLDER);
    gtk_file_chooser_set_show_hidden(GTK_FILE_CHOOSER(chooser), TRUE);
    gtk_file_chooser_set_current_folder(GTK_FILE_CHOOSER(chooser), g_get_home_dir());
    gtk_box_pack_start(GTK_BOX(gtk_dialog_get_content_area(GTK_DIALOG(dlg))), chooser, TRUE, TRUE, 0);
    gtk_window_set_default_size(GTK_WINDOW(dlg), 840, 530);
    gtk_widget_show_all(dlg);
    if (gtk_dialog_run(GTK_DIALOG(dlg)) == GTK_RESPONSE_ACCEPT) {
        char *path = gtk_file_chooser_get_filename(GTK_FILE_CHOOSER(chooser));
        if (path) add_path(path);
        g_free(path);
    }
    gtk_widget_destroy(dlg);
}

char *selection(void) {
    return gtk_combo_box_text_get_active_text(GTK_COMBO_BOX_TEXT(paths));
}

int choose_action(void) {
    for (;;) {
        action = 0;
        while (!action) gtk_main_iteration_do(TRUE);
        if (action < 0) return 0;
        if (action == 1) {
            browse();
            continue;
        }
        char *sel = selection();
        if (!sel || !sel[0]) {
            if (sel) g_free(sel);
            gtk_label_set_text(GTK_LABEL(status), "Сначала выберите папку с игрой.");
            continue;
        }
        g_free(sel);
        busy = 1;
        gtk_widget_set_sensitive(controls, FALSE);
        return action;
    }
}

void update(int percent, const char *text) {
    if (text) {
        gtk_progress_bar_set_fraction(GTK_PROGRESS_BAR(bar), (double)percent / 100.0);
        gtk_label_set_text(GTK_LABEL(status), text);
    }
    while (gtk_events_pending()) gtk_main_iteration();
}

void finish(int failed, const char *text) {
    busy = 0;
    gtk_widget_set_sensitive(controls, TRUE);
    gtk_progress_bar_set_fraction(GTK_PROGRESS_BAR(bar), failed ? 0.0 : 1.0);
    gtk_label_set_text(GTK_LABEL(status), text);
    while (gtk_events_pending()) gtk_main_iteration();
}
