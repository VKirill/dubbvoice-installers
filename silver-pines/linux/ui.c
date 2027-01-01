#include "ui.h"

static GtkWidget *window, *controls, *paths, *install, *status, *bar;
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

static void reset(GtkComboBox *box, gpointer data) {
    gtk_widget_set_sensitive(install, gtk_combo_box_get_active(box) >= 0);
    gtk_label_set_text(GTK_LABEL(status), "Закройте игру и дождитесь завершения загрузок Steam.");
    gtk_progress_bar_set_fraction(GTK_PROGRESS_BAR(bar), 0);
}

int launch(const void *image, size_t length) {
    if (!gtk_init_check(NULL, NULL)) return 0;
    window = gtk_window_new(GTK_WINDOW_TOPLEVEL);
    gtk_window_set_title(GTK_WINDOW(window), "Silver Pines · DUBBVOICE 2.0");
    gtk_window_set_default_size(GTK_WINDOW(window), 650, -1);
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
        "#dub #title {font-size: 30px; font-weight: bold;}"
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
    GdkPixbufLoader *loader = gdk_pixbuf_loader_new();
    if (gdk_pixbuf_loader_write(loader, image, length, NULL) && gdk_pixbuf_loader_close(loader, NULL)) {
        GdkPixbuf *avatar = gdk_pixbuf_loader_get_pixbuf(loader);
        gtk_window_set_icon(GTK_WINDOW(window), avatar);
        GdkPixbuf *small = gdk_pixbuf_scale_simple(avatar, 100, 100, GDK_INTERP_BILINEAR);
        pack(header, gtk_image_new_from_pixbuf(small), FALSE);
        g_object_unref(small);
    }
    g_object_unref(loader);
    GtkWidget *titles = gtk_box_new(GTK_ORIENTATION_VERTICAL, 4);
    pack(header, titles, TRUE);
    GtkWidget *note = label("DUBBVOICE     /     STEAM DECK");
    gtk_widget_set_name(note, "note");
    pack(titles, note, FALSE);
    GtkWidget *title = label("Silver Pines");
    gtk_widget_set_name(title, "title");
    pack(titles, title, FALSE);
    pack(titles, label("Русская озвучка 2.0    ·    Steam"), FALSE);

    controls = gtk_box_new(GTK_ORIENTATION_VERTICAL, 12);
    pack(box, controls, FALSE);
    pack(controls, label("Папка игры с Carpenter.exe"), FALSE);
    GtkWidget *row = gtk_box_new(GTK_ORIENTATION_HORIZONTAL, 10);
    paths = gtk_combo_box_text_new();
    GList *cells = gtk_cell_layout_get_cells(GTK_CELL_LAYOUT(paths));
    if (cells) g_object_set(cells->data, "ellipsize", PANGO_ELLIPSIZE_MIDDLE, "width-chars", 25, NULL);
    g_list_free(cells);
    pack(row, paths, TRUE);
    pack(row, button("Выбрать…", 1), FALSE);
    pack(controls, row, FALSE);
    GtkWidget *details = label("Для установки нужно 1,7 ГиБ свободного места на диске с игрой.\n"
        "Оригиналы сохранятся в папке игры, в _RuDubBackup.");
    gtk_widget_set_name(details, "details");
    pack(controls, details, FALSE);
    row = gtk_box_new(GTK_ORIENTATION_HORIZONTAL, 10);
    pack(row, button("Проверить", 2), FALSE);
    pack(row, button("Вернуть оригиналы", 3), TRUE);
    install = button("Установить озвучку", 4);
    gtk_widget_set_name(install, "primary");
    gtk_widget_set_sensitive(install, FALSE);
    pack(row, install, TRUE);
    pack(controls, row, FALSE);
    bar = gtk_progress_bar_new();
    pack(box, bar, FALSE);
    status = label("Игра не найдена. Нажмите «Выбрать…» и укажите папку с игрой.");
    pack(box, status, FALSE);
    g_signal_connect(paths, "changed", G_CALLBACK(reset), NULL);
    gtk_widget_show_all(window);
    return 1;
}

void add_path(const char *path) {
    gtk_combo_box_text_prepend_text(GTK_COMBO_BOX_TEXT(paths), path);
    gtk_combo_box_set_active(GTK_COMBO_BOX(paths), 0);
}

static void browse(void) {
    // GtkFileChooserDialog restores a desktop-sized window even on 1280×800.
    // Keep the native chooser, but size its parent for the Deck.
    GtkWidget *dlg = gtk_dialog_new_with_buttons("Выберите папку с Carpenter.exe", GTK_WINDOW(window),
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
        if (action == 1 || gtk_combo_box_get_active(GTK_COMBO_BOX(paths)) < 0) {
            browse();
            continue;
        }
        if (action != 2) {
            char *path = selection();
            const char *prompt = action == 4 ? "Установить озвучку в эту папку?" : "Удалить озвучку и вернуть оригиналы?";
            GtkWidget *dlg = gtk_message_dialog_new(GTK_WINDOW(window), GTK_DIALOG_MODAL,
                GTK_MESSAGE_QUESTION, GTK_BUTTONS_NONE, "%s", prompt);
            gtk_message_dialog_format_secondary_text(GTK_MESSAGE_DIALOG(dlg), "%s", path);
            g_free(path);
            gtk_dialog_add_buttons(GTK_DIALOG(dlg), "Отмена", GTK_RESPONSE_CANCEL,
                action == 4 ? "Установить" : "Вернуть оригиналы", GTK_RESPONSE_ACCEPT, NULL);
            gtk_dialog_set_default_response(GTK_DIALOG(dlg), GTK_RESPONSE_CANCEL);
            int response = gtk_dialog_run(GTK_DIALOG(dlg));
            gtk_widget_destroy(dlg);
            if (response != GTK_RESPONSE_ACCEPT) continue;
        }
        busy = 1;
        gtk_widget_set_sensitive(controls, FALSE);
        return action;
    }
}

void update(int percent, const char *text) {
    if (text) {
        gtk_label_set_text(GTK_LABEL(status), text);
        gtk_progress_bar_set_fraction(GTK_PROGRESS_BAR(bar), percent / 100.0);
    }
    while (gtk_events_pending()) gtk_main_iteration_do(FALSE);
}

void finish(int failed, const char *message) {
    update(failed ? 0 : 100, failed ? "Операция не завершена. Исправьте ошибку и повторите попытку." : message);
    if (failed) {
        GtkWidget *dlg = gtk_message_dialog_new(GTK_WINDOW(window), GTK_DIALOG_MODAL,
            GTK_MESSAGE_ERROR, GTK_BUTTONS_CLOSE, "%s", message);
        gtk_dialog_run(GTK_DIALOG(dlg));
        gtk_widget_destroy(dlg);
    }
    gtk_widget_set_sensitive(controls, TRUE);
    busy = 0;
}
