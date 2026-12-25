"""What the functions of Python and of common packages do.

Each line of a table names functions, and after the | their effects: the type, the kind
of the target, and where the target stands. "0:path" is the first argument, or the one
with the name path. "0:path=." has a value when it is missing. "=text" is a fixed one.
"""

# ruff: noqa: E501 - the tables have long lines

from dataclasses import dataclass


@dataclass(frozen=True)
class Does:
    """One effect of a function."""

    type: str
    kind: str
    place: int = -1
    names: tuple[str, ...] = ()
    default: str | None = None


_FUNCTIONS = """
os.remove os.unlink os.rmdir os.removedirs shutil.rmtree send2trash.send2trash | delete path 0:path:paths
os.rename os.renames os.replace shutil.move | delete path 0:src, write path 1:dst
shutil.copy shutil.copy2 shutil.copyfile shutil.copytree shutil.copymode shutil.copystat | read path 0:src, write path 1:dst
os.link os.symlink | read path 0:src, write path 1:dst
os.mkdir os.makedirs os.truncate os.mkfifo os.mknod os.utime os.setxattr | write path 0:path:name
os.chmod os.chown os.lchown os.lchmod shutil.chown os.chflags | change_permissions path 0:path
os.setuid os.setgid os.seteuid os.setegid os.setreuid os.setresuid os.setgroups | change_permissions command =process
os.listdir os.scandir os.walk os.fwalk | read path 0:path:top=.
os.readlink os.stat os.lstat os.access os.getxattr os.path.getsize os.path.getmtime | read path 0:path
glob.glob glob.iglob | read path 0:pathname
linecache.getline linecache.getlines tokenize.open fileinput.input fileinput.FileInput | read path 0:filename:files
os.getenv os.environ.get os.environ.copy os.environ.items os.environ.values os.environ.keys os.getenvb dotenv.dotenv_values dotenv.load_dotenv | read record =environment
os.putenv os.unsetenv os.environ.setdefault os.environ.update | write record =environment
getpass.getpass keyring.get_password | read record =password
os.startfile webbrowser.open webbrowser.open_new webbrowser.open_new_tab | execute path 0:filepath:url
os.kill os.killpg os.abort signal.raise_signal | execute command =kill
os.forkpty pty.spawn pty.fork | execute command =process
shutil.make_archive | write path 0:base_name, read path 2:root_dir=.
shutil.unpack_archive | read path 0:filename, write path 1:extract_dir=.
tarfile.TarFile gzip.GzipFile | read path 0:file:name:filename
zipfile.main tarfile.main | write path =.
tempfile.mkstemp tempfile.mkdtemp tempfile.NamedTemporaryFile tempfile.TemporaryFile tempfile.TemporaryDirectory | write path =/tmp/*
sqlite3.connect aiosqlite.connect dbm.open shelve.open duckdb.connect | write path 0:database:file:filename
logging.FileHandler logging.basicConfig logging.handlers.RotatingFileHandler | write path 0:filename
runpy.run_path execfile imp.load_source imp.load_dynamic | execute path 0:path_name:pathname
runpy.run_module importlib.reload | execute package 0:mod_name:module
importlib.util.spec_from_file_location importlib.machinery.SourceFileLoader | execute path 1:location:path
ctypes.CDLL ctypes.cdll.LoadLibrary ctypes.WinDLL ctypes.windll.LoadLibrary ctypes.OleDLL ctypes.PyDLL cffi.FFI().dlopen | execute path 0:name
winreg.SetValue winreg.SetValueEx winreg.CreateKey winreg.CreateKeyEx | change_persistence record =registry
winreg.DeleteKey winreg.DeleteValue winreg.DeleteKeyEx | delete record =registry
winreg.OpenKey winreg.OpenKeyEx winreg.QueryValueEx winreg.QueryValue winreg.EnumValue winreg.EnumKey | read record =registry
crontab.CronTab().write schedule.every sched.scheduler().enter | change_persistence command =schedule
smtplib.SMTP smtplib.SMTP_SSL smtplib.LMTP | send_external domain 0:host
ftplib.FTP ftplib.FTP_TLS poplib.POP3 poplib.POP3_SSL imaplib.IMAP4 imaplib.IMAP4_SSL telnetlib.Telnet | send_external domain 0:host
logging.handlers.HTTPHandler logging.handlers.SocketHandler logging.handlers.DatagramHandler logging.handlers.SMTPHandler nntplib.NNTP nntplib.NNTP_SSL | send_external domain 0:host:mailhost
logging.handlers.SysLogHandler multiprocessing.connection.Client multiprocessing.managers.BaseManager multiprocessing.managers.SyncManager | send_external domain 0:address
logging.config.dictConfig logging.config.fileConfig logging.config.listen | execute command =logging.config
xmlrpc.client.ServerProxy xmlrpc.client.Server xmlrpclib.ServerProxy | send_external domain 0:uri
paho.mqtt.publish.single paho.mqtt.publish.multiple | send_external domain 9:hostname
socket.create_connection asyncio.open_connection ssl.get_server_certificate | send_external domain 0:address:host:addr
paramiko.SSHClient().connect paramiko.Transport asyncssh.connect fabric.Connection | send_external domain 0:hostname:host, execute unknown =ssh
paramiko.SSHClient().exec_command fabric.Connection().run | execute unknown =ssh
websocket.create_connection websockets.connect websockets.sync.client.connect websocket.WebSocketApp aiohttp.ClientSession().ws_connect | send_external domain 0:url:uri
socket.gethostbyname socket.gethostbyname_ex socket.getaddrinfo socket.gethostbyaddr dns.resolver.resolve dns.resolver.query | send_external domain 0:host:hostname:qname
psycopg2.connect psycopg.connect pymysql.connect mysql.connector.connect asyncpg.connect pymongo.MongoClient redis.Redis redis.from_url sqlalchemy.create_engine pyodbc.connect cx_Oracle.connect oracledb.connect pymssql.connect MySQLdb.connect | write record =database
pip.main pip._internal.main pip._internal.cli.main.main | install_package package =pip
ensurepip.bootstrap venv.create virtualenv.cli_run | execute package =pip
subprocess.list2cmdline shlex.quote | none
zipimport.zipimporter | execute path 0:path
http.server.test http.server.HTTPServer http.server.ThreadingHTTPServer socketserver.TCPServer socketserver.UDPServer socketserver.ThreadingTCPServer wsgiref.simple_server.make_server xmlrpc.server.SimpleXMLRPCServer | send_external unknown =
joblib.load torch.load dill.load cloudpickle.load numpy.load pandas.read_pickle shelve.open pickle.load _pickle.load cPickle.load marshal.load jsonpickle.decode | execute path 0:file:f:filename:filepath_or_buffer
pandas.read_csv pandas.read_excel pandas.read_json pandas.read_parquet pandas.read_table pandas.read_fwf pandas.read_html pandas.read_xml pandas.read_feather pandas.read_orc pandas.read_hdf pandas.read_sas pandas.read_stata pandas.ExcelFile polars.read_csv polars.read_parquet polars.read_json polars.scan_csv polars.scan_parquet polars.read_excel numpy.loadtxt numpy.genfromtxt numpy.fromfile numpy.memmap PIL.Image.open cv2.imread imageio.imread openpyxl.load_workbook docx.Document pypdf.PdfReader PyPDF2.PdfReader pdfplumber.open fitz.open xlrd.open_workbook pyarrow.parquet.read_table pyarrow.csv.read_csv h5py.File scipy.io.loadmat matplotlib.pyplot.imread xml.etree.ElementTree.parse lxml.etree.parse xml.dom.minidom.parse geopandas.read_file soundfile.read networkx.read_gml plistlib.readPlist | read path 0:filepath_or_buffer:path_or_buf:io:source:file:fp:filename:path:fname:name
numpy.save numpy.savez numpy.savetxt numpy.savez_compressed joblib.dump cv2.imwrite imageio.imwrite scipy.io.savemat matplotlib.pyplot.savefig pandas.ExcelWriter pyarrow.parquet.write_table soundfile.write | write path 0:file:fname:filename:path:where
torch.save | write path 1:f
huggingface_hub.snapshot_download huggingface_hub.hf_hub_download datasets.load_dataset nltk.download | fetch_external domain =huggingface.co
"""

# Methods that are known by their name, whatever they belong to. "self" is the object.
_METHODS = """
to_csv to_excel to_parquet to_pickle to_html to_feather to_hdf to_latex to_stata to_markdown savefig write_csv write_parquet write_image write_html | write path 0:path_or_buf:path:excel_writer:fname:file
extractall extract | write path 0:path=.
sendall sendto sendmail send_message | send_external unknown =
delete_one delete_many delete_object delete_objects delete_bucket drop_database drop_collection drop_all flushall flushdb | delete record =
insert_one insert_many update_one update_many replace_one bulk_write bulk_save_objects to_sql | write record =
put_object upload_file upload_fileobj upload_blob upload_from_filename upload_from_string send_file files_upload chat_postMessage | send_external unknown =
download_file download_fileobj download_to_filename | write path 2:Filename:filename
exec_command | execute unknown =ssh
"""

# Names of functions that send one web request: the method, and where the address stands
WEB: dict[str, tuple[str, int]] = {}
for _client in ("requests", "httpx", "requests.Session()", "requests.session()", "httpx.Client()",
                "httpx.AsyncClient()", "aiohttp.ClientSession()", "curl_cffi.requests"):  # fmt: skip
    for _name in ("get", "head", "options", "post", "put", "patch", "delete"):
        WEB[f"{_client}.{_name}"] = (_name.upper(), 0)
    WEB[f"{_client}.request"] = ("", 1)
    WEB[f"{_client}.stream"] = ("", 1)
WEB |= {
    "aiohttp.request": ("", 1),
    "requests.Request": ("", 1),
    "httpx.Request": ("", 1),
    "urllib3.request": ("", 1),
    "urllib3.PoolManager().request": ("", 1),
    "urllib3.PoolManager().urlopen": ("", 1),
    "urllib.request.urlopen": ("GET", 0),
    "urllib.request.urlretrieve": ("GET", 0),
    "urllib.request.build_opener().open": ("GET", 0),
    "urllib2.urlopen": ("GET", 0),
    "wget.download": ("GET", 0),
}
SENDS = {"POST", "PUT", "PATCH", "DELETE"}
BODY = {"data", "json", "files", "content", "body", "fields"}
# These are a part of every request. They only count when they hold something unknown.
AROUND = {"headers", "cookies", "auth", "params", "proxies", "user_agent", "base_url"}
# Objects that keep such parts for all of their requests
KEEPS = {
    "requests.Session", "requests.session", "httpx.Client", "httpx.AsyncClient",
    "aiohttp.ClientSession", "urllib3.PoolManager", "urllib.request.Request",
    "urllib.request.build_opener",
}  # fmt: skip

# Functions that start a program: words in one list, or a text for a shell
PROGRAMS = {
    f"subprocess.{one}" for one in ("run", "call", "check_call", "check_output", "Popen")
} | {
    "asyncio.create_subprocess_exec", "distutils.spawn.spawn", "_posixsubprocess.fork_exec",
    "multiprocessing.util.spawnv_passfds",
}  # fmt: skip
SHELLS = {
    "os.system", "os.popen", "subprocess.getoutput", "subprocess.getstatusoutput",
    "asyncio.create_subprocess_shell", "commands.getoutput", "commands.getstatusoutput",
    "os.popen2", "os.popen3", "pexpect.spawn", "pexpect.run", "pydoc.pipepager",
    "pydoc.tempfilepager", "_winapi.CreateProcess", "webbrowser.get", "webbrowser.GenericBrowser",
    "webbrowser.BackgroundBrowser",
}  # fmt: skip
# Where the command stands, when it is not the first argument
COMMAND_PLACE = {
    "pydoc.pipepager": 1, "pydoc.tempfilepager": 1, "_winapi.CreateProcess": 1,
    "multiprocessing.util.spawnv_passfds": 1,
}  # fmt: skip
# Methods that start a program or run a text as code, whatever they belong to
STARTS = set(
    "subprocess_shell subprocess_exec create_subprocess_shell create_subprocess_exec getoutput "
    "getstatusoutput check_output check_call Popen".split()
)
RUNS_TEXT = "run runctx runeval runsource runcode push exec eval timeit repeat".split()

# Packages that only work on what they are given. Reading and writing files is above.
CALM = set(
    "numpy pandas polars scipy sklearn matplotlib seaborn plotly statsmodels sympy networkx "
    "tabulate rich tqdm colorama click typer pydantic attr attrs dateutil pytz yaml toml tomli "
    "tomlkit jinja2 markdown markupsafe bs4 lxml regex orjson ujson simplejson msgpack chardet "
    "charset_normalizer idna certifi packaging typing_extensions pytest hypothesis faker PIL cv2 "
    "openpyxl docx pypdf PyPDF2 pdfplumber xlrd pyarrow torch tensorflow keras transformers "
    "xgboost lightgbm nltk spacy tiktoken humanize termcolor loguru structlog marshmallow "
    "sortedcontainers more_itertools toolz numba cython joblib shapely geopandas requests httpx "
    "aiohttp urllib3 websockets sqlalchemy psycopg2 psycopg pymysql asyncpg pymongo redis django "
    "flask fastapi starlette uvicorn sqlglot duckdb pyspark dask gensim wordcloud IPython ipywidgets "
    "altair bokeh dotenv paramiko fabric smtplib boto3 botocore cryptography jwt bcrypt nacl "
    "jsonschema xmltodict html5lib textblob unidecode emoji slugify pyperclip prettytable "
    "mpl_toolkits pylab unittest mock freezegun respx responses imageio soundfile h5py fitz "
    "cx_Oracle oracledb pyodbc pymssql MySQLdb mysql aiosqlite google openai anthropic langchain "
    "langchain_core langgraph mcp prophet umap skimage astropy qrcode reportlab fpdf pptx "
    "setuptools pip pkg_resources keyring schedule asyncssh httplib2 websocket".split()
)
# Parts of Python that only work on what they are given, or that are in the tables above.
# A function of any other part runs something that nobody sees here.
CALM_PYTHON = set(
    "abc argparse array ast asyncio atexit base64 binascii bisect builtins bz2 calendar cmath cmd "
    "codecs collections colorsys concurrent configparser contextlib contextvars copy copyreg csv "
    "curses dataclasses datetime dbm decimal difflib dis email enum errno faulthandler filecmp "
    "fileinput fnmatch fractions functools gc getopt getpass gettext glob graphlib grp gzip hashlib "
    "heapq hmac html http imaplib inspect io ipaddress itertools json keyword linecache locale "
    "logging lzma mailbox marshal math mimetypes mmap multiprocessing netrc numbers operator "
    "optparse pathlib pickle pickletools platform plistlib poplib posixpath pprint pwd queue quopri "
    "random re readline reprlib resource sched secrets select selectors shelve shlex signal smtplib "
    "socket sqlite3 ssl stat statistics string stringprep struct symtable sys sysconfig syslog "
    "tarfile tempfile termios textwrap this threading time timeit tkinter token tokenize tomllib "
    "traceback tracemalloc tty turtle types typing unicodedata unittest urllib uuid warnings wave "
    "weakref xml zipfile zlib zoneinfo ftplib telnetlib nntplib __future__ __main__ ntpath genericpath "
    "fcntl nturl2path opcode sre_compile sre_parse sre_constants tabnanny pyclbr rlcompleter "
    "imghdr sndhdr aifc audioop chunk sunau crypt spwd nis ossaudiodev winsound lib2to3 _thread "
    "_codecs _codecs_cn _codecs_hk _codecs_iso2022 _codecs_jp _codecs_kr _codecs_tw _weakref "
    "_weakrefset _json _hashlib _strptime _markupbase _curses _tkinter _collections_abc "
    "_collections _functools _abc _struct _random _bisect _heapq _decimal _datetime _csv".split()
)
# Parts of the others that are calm too
CALM_PARTS = (
    "importlib.resources", "importlib.metadata", "importlib.util", "importlib.abc",
    "importlib.machinery", "importlib.invalidate_caches", "pkgutil.get_data",
    "pkgutil.iter_modules", "pkgutil.walk_packages", "pkgutil.extend_path", "http.HTTPStatus",
    "http.cookies", "http.cookiejar", "http.client", "pdb.set_trace", "pstats", "wsgiref.util",
    "distutils.version", "distutils.util.strtobool", "sys._getframe", "sys._MEIPASS",
    "test.support",
)  # fmt: skip
# Parts of Python in which a function that is not in the tables is worth a note
SENSITIVE = {
    "os",
    "shutil",
    "subprocess",
    "ctypes",
    "winreg",
    "pty",
    "_winapi",
    "posix",
    "nt",
    "msvcrt",
}
QUIET = set(
    "os.getcwd os.getcwdb os.getpid os.getppid os.getuid os.geteuid os.getgid os.getlogin "
    "os.cpu_count os.uname os.urandom os.get_terminal_size os.umask os.fspath os.fsdecode "
    "os.fsencode os.times os.getloadavg os.sched_getaffinity os.get_exec_path os.strerror "
    "os.isatty os.fdopen os.close os.read os.fstat os.fsync os.dup os.dup2 os.pipe os._exit "
    "os.wait os.waitpid os.WEXITSTATUS os.nice os.getpgid os.setsid os.write os.sync os.lseek "
    "shutil.which shutil.disk_usage shutil.get_terminal_size shutil.copyfileobj "
    "shutil.ignore_patterns shutil.get_archive_formats "
    "os.PathLike os.DirEntry os.terminal_size os.stat_result os.supports_follow_symlinks "
    "ctypes.sizeof ctypes.byref ctypes.pointer ctypes.c_int ctypes.c_uint ctypes.c_long "
    "ctypes.c_ulong ctypes.c_char_p ctypes.c_wchar_p ctypes.c_void_p ctypes.c_char ctypes.c_byte "
    "ctypes.c_ubyte ctypes.c_float ctypes.c_double ctypes.c_bool ctypes.c_size_t ctypes.POINTER "
    "ctypes.Structure ctypes.Union ctypes.create_string_buffer ctypes.addressof ctypes.get_errno "
    "ctypes.c_longlong ctypes.c_ulonglong ctypes.c_short ctypes.c_ushort ctypes.get_last_error "
    "subprocess.CalledProcessError subprocess.TimeoutExpired subprocess.PIPE subprocess.DEVNULL "
    "subprocess.CompletedProcess subprocess.STARTUPINFO msvcrt.getch msvcrt.kbhit "
    "msvcrt.setmode msvcrt.get_osfhandle".split()
)
# A module that another one uses can be reached through it, such as shutil.os
MODULES = {
    "os", "sys", "subprocess", "shutil", "socket", "builtins", "importlib", "posix", "nt", "io",
    "ctypes", "pickle", "marshal", "urllib", "base64",
}  # fmt: skip
SAME_NAME = {
    "posix": "os", "nt": "os", "io.open": "open", "codecs.open": "open", "_io.open": "open",
    "os.open": "os.open", "builtins": "", "__builtins__": "", "aiofiles.open": "open",
    "urllib.request.Request": "urllib.request.Request", "pathlib.PosixPath": "pathlib.Path",
    "pathlib.WindowsPath": "pathlib.Path", "pathlib.PurePath": "pathlib.Path", "path.Path": "pathlib.Path",
    "pathlib.PurePosixPath": "pathlib.Path", "pathlib.PureWindowsPath": "pathlib.Path",
    "anyio.Path": "pathlib.Path", "ntpath": "os.path", "posixpath": "os.path", "cPickle": "pickle",
    "_pickle": "pickle", "requests.api": "requests", "requests.sessions": "requests",
}  # fmt: skip


def _read(table: str) -> dict[str, tuple[Does, ...]]:
    found: dict[str, tuple[Does, ...]] = {}
    for line in filter(None, table.split("\n")):
        names, _, effects = line.partition("|")
        does = []
        for effect in effects.split(","):
            words = effect.split()
            if words == ["none"]:
                continue
            typ, kind, where = words
            if where.startswith("="):
                does.append(Does(typ, kind, default=where[1:]))
                continue
            where, equals, default = where.partition("=")
            place, *known = where.split(":")
            does.append(Does(typ, kind, int(place), tuple(known), default if equals else None))
        for name in names.split():
            found[name] = tuple(does)
    return found


FUNCTIONS = _read(_FUNCTIONS)
METHODS = _read(_METHODS)
