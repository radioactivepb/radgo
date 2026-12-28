package privilege

// CheckMenuFolder fails when the folder of every user's Start menu is not
// one that an administrator's program can write a shortcut to: when it is a
// link, or when users can add or change files in it. sys/elevate, which reads
// access lists, sets it.
var CheckMenuFolder func(dir string) error
