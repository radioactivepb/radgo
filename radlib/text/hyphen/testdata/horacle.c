// Dev-only oracle for radlib-go text/hyphen: reads words (one per line,
// dictionary encoding, already lower-case) and prints, tab separated:
// the hyphenated word (hnj_hyphen_hyphenate2's hword), the hyphens vector
// and each replacement as index:rep:pos:cut. Usage: horacle dict.dic < words
#include "hyphen.h"
#include <stdio.h>
#include <stdlib.h>
#include <string.h>
int main(int argc, char **argv) {
  HyphenDict *d = hnj_hyphen_load(argv[1]);
  if (!d) { fprintf(stderr, "load failed\n"); return 1; }
  char buf[4096];
  while (fgets(buf, sizeof buf, stdin)) {
    int n = strlen(buf);
    if (n && buf[n-1] == '\n') buf[--n] = 0;
    if (n == 0) { printf("\n"); continue; }
    char *hyph = calloc(n + 5, 1), *hword = calloc(n * 2 + 1, 1);
    char **rep = NULL; int *pos = NULL, *cut = NULL;
    if (hnj_hyphen_hyphenate2(d, buf, n, hyph, hword, &rep, &pos, &cut)) { printf("ERR\n"); continue; }
    printf("%s\t%s\t", hword, hyph);
    if (rep) for (int i = 0; i < n; i++) if (rep[i]) { printf("%d:%s:%d:%d ", i, rep[i], pos[i], cut[i]); free(rep[i]); }
    printf("\n");
    free(rep); free(pos); free(cut); free(hyph); free(hword);
  }
  return 0;
}
