package p

type I interface{ M() }

type J interface{ M() }

func Use(i I) {}
