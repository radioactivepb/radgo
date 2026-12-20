// Dev-only oracle: reads words (one per line, dictionary encoding) and prints
// spell result and suggestions. Usage: oracle aff dic [s] < words
#include "hunspell.hxx"
#include <iostream>
#include <string>
int main(int argc, char** argv) {
  Hunspell h(argv[1], argv[2]);
  bool sug = argc > 3 && std::string(argv[3]).find('s') != std::string::npos;
  bool stem = argc > 3 && std::string(argv[3]).find('t') != std::string::npos;
  std::string line;
  while (std::getline(std::cin, line)) {
    std::cout << (h.spell(line) ? 1 : 0);
    if (sug) {
      std::cout << '\t';
      auto s = h.suggest(line);
      for (size_t i = 0; i < s.size(); i++) { if (i) std::cout << '\x1f'; std::cout << s[i]; }
    }
    if (stem) {
      std::cout << '\t';
      auto s = h.stem(line);
      for (size_t i = 0; i < s.size(); i++) { if (i) std::cout << '\x1f'; std::cout << s[i]; }
    }
    std::cout << '\n';
  }
}
