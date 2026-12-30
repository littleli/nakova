/* Optional Unix diagnostic: isolate dlclose-related findings from the Go FFI.
 * Usage: lifetime LIBRARY REPOSITORY OPEN_COUNT UNLOAD(0|1)
 * Build on macOS: cc -g tools/lifetime.c -o /tmp/nakova-lifetime
 * Build on Linux: cc -g tools/lifetime.c -ldl -o /tmp/nakova-lifetime
 */
#include <dlfcn.h>
#include <stdio.h>
#include <stdlib.h>

int main(int argc, char **argv) {
    if (argc != 5) return 2;
    void *lib = dlopen(argv[1], RTLD_NOW | RTLD_LOCAL);
    if (!lib) { fprintf(stderr, "%s\n", dlerror()); return 3; }
    int (*init)(void) = dlsym(lib, "git_libgit2_init");
    int (*shutdown)(void) = dlsym(lib, "git_libgit2_shutdown");
    int (*open_repo)(void **, const char *) = dlsym(lib, "git_repository_open");
    void (*free_repo)(void *) = dlsym(lib, "git_repository_free");
    if (!init || !shutdown || !open_repo || !free_repo) return 4;
    if (init() < 0) return 5;
    for (int i = 0; i < atoi(argv[3]); i++) {
        void *repo;
        if (open_repo(&repo, argv[2]) < 0) return 6;
        free_repo(repo);
    }
    shutdown();
    if (atoi(argv[4])) dlclose(lib);
    return 0;
}
