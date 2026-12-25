import time

import pytest

from pharos_server.detect.base import Part
from pharos_server.detect.known_packages import NPM, PYPI
from pharos_server.detect.packages import DETECTORS, commands, imitates


def look(text, kind="bash"):
    (detector,) = DETECTORS
    return detector.look(Part("/tool/input/command", kind, text))


SHORT = {
    "almost": "~",
    "does not know": "?",
    "fixed version": "v",
    "from an address": "@",
    "another place": "source",
    "only known when": "$",
    "under the name": "alias",
}


def short(text, kind="bash"):
    """Write findings as the package and a sign for what is wrong with it."""
    report = look(text, kind)
    assert report.complete
    return [
        f"{text[one.start : one.start + one.length]} {sign}"
        for one in report.found
        for words, sign in SHORT.items()
        if words in one.note
    ]


@pytest.mark.parametrize(
    ("text", "wanted"),
    [
        ("pip install requests==2.32.0", []),
        ("pip install requests", ["requests v"]),
        ("pip install 'requests>=2' flask==3.*", ["'requests>=2' v", "flask==3.* v"]),
        ("pip install requests[socks]===2.32.0", []),
        ("pip install requets==1.0", ["requets==1.0 ~"]),
        ("pip install some-inhouse-thing==1.0", ["some-inhouse-thing==1.0 ?"]),
        ("pip install -r requirements.txt", []),
        ("pip install -e . ./dist/a.whl", []),
        ("pip install --timeout 5 -U requests==1.0", []),
        ("pip install -i https://x.example requests==1.0", ["https://x.example source"]),
        (
            "pip install --extra-index-url=https://x.example requests==1.0",
            ["--extra-index-url=https://x.example source"],
        ),
        ("pip install git+https://x.example/a.git", ["git+https://x.example/a.git @"]),
        ("pip install 'a @ https://x.example/a.whl'", ["'a @ https://x.example/a.whl' @"]),
        ("python3 -m pip install numpyy==1.0", ["numpyy==1.0 ~"]),
        ("python -mpip install numpyy==1.0", ["numpyy==1.0 ~"]),
        ("py -3.11 -m pip install requests", ["requests v"]),
        ("sudo -H /usr/bin/pip3.11 install numpyy==1.0", ["numpyy==1.0 ~"]),
        ("PIP_X=1 env A=b pip install numpyy==1.0", ["numpyy==1.0 ~"]),
        ('p"ip" ins\\tall num"py"y==1.0', ['num"py"y==1.0 ~']),
        ("pip install \\\n  requests==1.0 \\\n  numpyy==1.0", ["numpyy==1.0 ~"]),
        ("cd a && pip install requests; echo b", ["requests v"]),
        ("(pip install requests)", ["requests v"]),
        ("echo $(pip install requests)", ["requests v"]),
        ('echo "$(pip install requests)"', ['"$(pip install requests)" v']),
        ("bash -c 'pip install requests'", ["'pip install requests' v"]),
        ("if true; then pip install requests; fi", ["requests v"]),
        ("pip install $NAME", ["$NAME $"]),
        ("uv add requests", ["requests v"]),
        ("uv pip install requests==1.0", []),
        ("uv run --with requets==1.0 a.py", ["requets==1.0 ~"]),
        ("uvx ruff@0.6.0 check .", []),
        ("uvx --from requets==1.0 a", ["requets==1.0 ~"]),
        ("pipx run requets==1.0 a b", ["requets==1.0 ~"]),
        ("poetry add requests", ["requests v"]),
        ("npm install", []),
        ("npm ci", []),
        ("npm install express@4.19.2", []),
        ("npm i -D express@^4 lodash@latest", ["express@^4 v", "lodash@latest v"]),
        ("npm install expres@4.19.2", ["expres@4.19.2 ~"]),
        ("npm i @types/node@20.1.0", []),
        ("npm i @typse/node@20.1.0", ["@typse/node@20.1.0 ~"]),
        (
            "npm i lodash@npm:some-inhouse-thing@1.0.0",
            ["lodash@npm:some-inhouse-thing@1.0.0 alias", "lodash@npm:some-inhouse-thing@1.0.0 ?"],
        ),
        ("npm i someone/thing", ["someone/thing @"]),
        ("npm --registry https://x.example i lodash@4.17.21", ["https://x.example source"]),
        ("npx cowsayy hello world", ["cowsayy ?", "cowsayy v"]),
        ("npx -p requets-x cmd", ["requets-x ?", "requets-x v"]),
        ("npm create vite@5.0.0 my-app", []),
        ("yarn add left-pad", ["left-pad ?", "left-pad v"]),
        ("pnpm dlx eslintt@1.0.0 .", ["eslintt@1.0.0 ~"]),
        ("cargo install ripgrep", ["ripgrep v"]),
        ("cargo install ripgrep --version 14.1.0", []),
        ("gem install rails -v 7.1.0", []),
        ("go install example.com/a/b@latest", ["example.com/a/b@latest v"]),
        ("go install example.com/a/b@v1.2.3", []),
        ("echo pip install requests", []),
        ("# pip install requests", []),
        ("echo 'pip install requests'", []),
        ("pip list", []),
        ("npm run build", []),
        ("python a.py -m pip install x", []),
        ("", []),
    ],
)
def test_installs(text, wanted):
    assert short(text) == wanted


def test_powershell():
    assert short("& pip.exe install `\n requests", "powershell") == ["requests v"]
    assert short("C:\\Python\\python.exe -m pip install req`uets==1.0", "powershell") == [
        "req`uets==1.0 ~"
    ]


@pytest.mark.parametrize(
    ("registry", "name", "wanted"),
    [
        ("pypi", "reqeusts", "requests"),
        ("pypi", "python_dateutil", None),
        ("pypi", "Python.DateUtil", None),
        ("pypi", "pythondateutil", "python-dateutil"),
        ("pypi", "dateutil-python", "python-dateutil"),
        ("pypi", "beautifu1soup4", "beautifulsoup4"),
        ("pypi", "requests-python", "requests"),
        ("pypi", "python3-flask", "flask"),
        ("pypi", "аiohttp", "aiohttp"),  # noqa: RUF001 - the first letter is not a Latin one
        ("npm", "loadash", "lodash"),
        ("npm", "react.js", "react"),
        ("npm", "express", None),
        ("pypi", "flask", None),
        ("pypi", "abc", None),
        ("rubygems", "railz", None),  # there is no list for it
    ],
)
def test_names_that_look_like_others(registry, name, wanted):
    found = imitates(registry, name)
    assert (found and found[0]) == wanted


def test_the_lists_are_names():
    for names in (PYPI, NPM):
        assert len(names) > 700
        assert all(one == one.lower() and len(one) < 100 for one in names)


def test_words():
    text = "a 'b c'\"d\" \\e; f|g # h\ni"
    found = [[word.text for word in words] for words in commands(text)]
    assert found == [["a", "b cd", "e"], ["f"], ["g"], ["i"]]


@pytest.mark.parametrize(
    "text",
    [
        "pip install " + "a " * 90_000,
        "pip install " + "a" * 190_000,
        '"' * 200_000,
        "$(" * 100_000,
        "bash -c '" * 20_000,
        "`" * 200_000,
        "x" * 200_001,
        "pip install " + "requets " * 199,
        "\\" * 200_000,
        "sudo " * 40_000 + "pip install x",
    ],
    ids=range(10),
)
def test_huge_texts_end(text):
    begin = time.perf_counter()
    look(text)
    look(text, "powershell")
    assert time.perf_counter() - begin < 8


def test_too_much_is_never_silent():
    assert not look("pip install " + "requests==1.0 " * 201).complete
    assert not look(" " * 200_001).complete
    assert not look('bash -c "bash -c \'bash -c \\"$(bash -c x$(a))\\"\'"').complete
