#include <gtk/gtk.h>

int launch(const void *image, size_t length);
void add_path(const char *path);
int choose_action(void);
char *selection(void);
void update(int percent, const char *text);
void finish(int failed, const char *message);
