pub fn quote() -> char {
    let q = '"'; // real one
    let s = "a // not a comment";
    let e = '\''; // real two
    let u = '\u{2F}'; // real three
    q
}

pub fn first<'a>(x: &'a str, _y: &'a str) -> &'a str {
    x // real four
}
