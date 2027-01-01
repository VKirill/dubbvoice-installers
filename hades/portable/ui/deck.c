// Native SteamOS desktop launcher for Hades DUBBVOICE 1.0. No shell, Wine or network.
#include <gtk/gtk.h>

static GtkWidget *window, *form, *entry, *status, *progress;
static gchar *folder, *engine;
static gboolean busy;

static gboolean closing(GtkWidget *widget, GdkEvent *event, gpointer data) {
    return busy;
}

static void browse(GtkButton *button, gpointer data) {
    GtkWidget *dialog = gtk_file_chooser_dialog_new("Выберите папку Hades", GTK_WINDOW(window),
        GTK_FILE_CHOOSER_ACTION_SELECT_FOLDER, "Отмена", GTK_RESPONSE_CANCEL, "Выбрать", GTK_RESPONSE_ACCEPT, NULL);
    if (gtk_dialog_run(GTK_DIALOG(dialog)) == GTK_RESPONSE_ACCEPT) {
        gchar *path = gtk_file_chooser_get_filename(GTK_FILE_CHOOSER(dialog));
        gtk_entry_set_text(GTK_ENTRY(entry), path);
        g_free(path);
    }
    gtk_widget_destroy(dialog);
}

static gboolean update(gpointer line) {
    gchar **parts = g_strsplit(line, "\t", 2);
    if (parts[1]) gtk_progress_bar_set_fraction(GTK_PROGRESS_BAR(progress), atoi(parts[0]) / 100.);
    gtk_label_set_text(GTK_LABEL(status), parts[1] ? parts[1] : parts[0]);
    g_strfreev(parts);
    g_free(line);
    return G_SOURCE_REMOVE;
}

static void read_status(GTask *task, gpointer unused, gpointer data, GCancellable *cancel) {
    GSubprocess *child = data;
    GDataInputStream *out = g_data_input_stream_new(g_subprocess_get_stdout_pipe(child));
    gchar *line;
    GError *error = NULL;
    while ((line = g_data_input_stream_read_line_utf8(out, NULL, NULL, &error)))
        g_main_context_invoke(NULL, update, line);
    g_object_unref(out);
    if (error) g_task_return_error(task, error);
    else g_task_return_boolean(task, g_subprocess_wait_check(child, NULL, NULL));
}

static void finished(GObject *source, GAsyncResult *result, gpointer data) {
    GError *error = NULL;
    if (!g_task_propagate_boolean(G_TASK(result), &error)) {
        gtk_progress_bar_set_fraction(GTK_PROGRESS_BAR(progress), 0);
        if (error) {
            gtk_label_set_text(GTK_LABEL(status), error->message);
            g_error_free(error);
        }
    }
    busy = FALSE;
    gtk_widget_set_sensitive(form, TRUE);
}

static void run(GtkButton *button, gpointer action) {
    const char *path = gtk_entry_get_text(GTK_ENTRY(entry));
    if (busy) return;
    if (!g_path_is_absolute(path)) {
        gtk_label_set_text(GTK_LABEL(status), "Выберите папку Hades.");
        return;
    }
    GError *error = NULL;
    GSubprocess *child = g_subprocess_new(G_SUBPROCESS_FLAGS_STDOUT_PIPE | G_SUBPROCESS_FLAGS_STDERR_MERGE,
        &error, engine, (char *)action, path, NULL);
    if (!child) {
        gtk_label_set_text(GTK_LABEL(status), error->message);
        g_error_free(error);
        return;
    }
    busy = TRUE;
    gtk_widget_set_sensitive(form, FALSE);
    gtk_progress_bar_set_fraction(GTK_PROGRESS_BAR(progress), 0);
    gtk_label_set_text(GTK_LABEL(status), "Проверяем файлы…");
    GTask *task = g_task_new(NULL, NULL, finished, NULL);
    g_task_set_task_data(task, child, g_object_unref);
    g_task_run_in_thread(task, read_status);
    g_object_unref(task);
}

static GtkWidget *add(GtkWidget *box, GtkWidget *widget, gboolean expand) {
    gtk_box_pack_start(GTK_BOX(box), widget, expand, TRUE, 0);
    return widget;
}

static GtkWidget *label(GtkWidget *box, const char *markup) {
    GtkWidget *text = add(box, gtk_label_new(NULL), FALSE);
    gtk_label_set_markup(GTK_LABEL(text), markup);
    gtk_label_set_xalign(GTK_LABEL(text), 0);
    return text;
}

static void button(GtkWidget *box, const char *title, GCallback callback, char *action) {
    GtkWidget *btn = add(box, gtk_button_new_with_label(title), action != NULL);
    g_signal_connect(btn, "clicked", callback, action);
    if (action && g_str_equal(action, "install"))
        gtk_style_context_add_class(gtk_widget_get_style_context(btn), GTK_STYLE_CLASS_SUGGESTED_ACTION);
}

int main(int argc, char **argv) {
    gtk_init(&argc, &argv);
    gchar *self = g_file_read_link("/proc/self/exe", NULL);
    if (!self) return 1;
    folder = g_path_get_dirname(self);
    engine = g_build_filename(folder, "dub-core", NULL);
    g_object_set(gtk_settings_get_default(), "gtk-application-prefer-dark-theme", TRUE, NULL);
    window = gtk_window_new(GTK_WINDOW_TOPLEVEL);
    gtk_window_set_title(GTK_WINDOW(window), "DUBBVOICE  ·  Hades");
    gtk_window_set_default_size(GTK_WINDOW(window), 694, 380);
    gtk_window_set_position(GTK_WINDOW(window), GTK_WIN_POS_CENTER);
    gtk_container_set_border_width(GTK_CONTAINER(window), 26);
    g_signal_connect(window, "delete-event", G_CALLBACK(closing), NULL);
    g_signal_connect(window, "destroy", G_CALLBACK(gtk_main_quit), NULL);
    GtkWidget *box = gtk_box_new(GTK_ORIENTATION_VERTICAL, 14);
    gtk_container_add(GTK_CONTAINER(window), box);
    GtkWidget *head = add(box, gtk_box_new(GTK_ORIENTATION_HORIZONTAL, 12), FALSE);
    GtkWidget *title = add(head, gtk_box_new(GTK_ORIENTATION_VERTICAL, 9), TRUE);
    label(title, "<b>DUBBVOICE    /    Steam Deck</b>");
    label(title, "<span size='xx-large'><b>Hades</b></span>");
    label(title, "<small>Русская озвучка 1.0 · 19 401 реплика · 26,96 ч</small>");
    gchar *icon = g_build_filename(folder, "voxy_avatar.png", NULL);
    GdkPixbuf *pic = gdk_pixbuf_new_from_file_at_scale(icon, 100, 100, TRUE, NULL);
    if (pic) {
        add(head, gtk_image_new_from_pixbuf(pic), FALSE);
        gtk_window_set_icon(GTK_WINDOW(window), pic);
        g_object_unref(pic);
    }
    form = add(box, gtk_box_new(GTK_ORIENTATION_VERTICAL, 14), FALSE);
    label(form, "Закройте игру. Оригинальные файлы сохраняются в _RuDubBackup.");
    GtkWidget *row = add(form, gtk_box_new(GTK_ORIENTATION_HORIZONTAL, 10), FALSE);
    entry = add(row, gtk_entry_new(), TRUE);
    gtk_entry_set_placeholder_text(GTK_ENTRY(entry), "Папка Hades в библиотеке Steam");
    button(row, "Выбрать…", G_CALLBACK(browse), NULL);
    row = add(form, gtk_box_new(GTK_ORIENTATION_HORIZONTAL, 10), FALSE);
    button(row, "Проверить", G_CALLBACK(run), "verify");
    button(row, "Вернуть оригинал", G_CALLBACK(run), "restore");
    button(row, "Установить озвучку", G_CALLBACK(run), "install");
    progress = add(box, gtk_progress_bar_new(), FALSE);
    status = label(box, "Выберите папку игры и нажмите «Проверить» или «Установить озвучку».");
    gtk_label_set_line_wrap(GTK_LABEL(status), TRUE);
    gtk_label_set_line_wrap_mode(GTK_LABEL(status), PANGO_WRAP_WORD_CHAR);
    gtk_label_set_max_width_chars(GTK_LABEL(status), 73);
    GSubprocess *search = g_subprocess_new(G_SUBPROCESS_FLAGS_STDOUT_PIPE, NULL, engine, "find", NULL);
    gchar *path = NULL;
    if (search && g_subprocess_communicate_utf8(search, NULL, NULL, &path, NULL, NULL) &&
        g_subprocess_get_successful(search) && path)
        gtk_entry_set_text(GTK_ENTRY(entry), g_strchomp(path));
    g_free(path);
    g_clear_object(&search);
    gtk_widget_show_all(window);
    gtk_window_set_focus(GTK_WINDOW(window), NULL);
    gtk_main();
    return 0;
}
