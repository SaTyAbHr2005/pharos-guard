"""Names of well-known packages, to notice a name that is almost one of them.

A package that is not listed here is not bad, only not known to us.

PYPI: the most downloaded packages of PyPI, from
https://hugovk.dev/top-pypi-packages/ (data of 1 December 2026, read on
24 December 2026), by Hugo van Kemenade and others. Their published copies on Zenodo
(https://zenodo.org/records/21096183) have the licence CC BY 4.0. Changed: about the
first 1,000 names were copied from the page, and a few can be missing.

NPM: the most downloaded packages of npm, from the package npm-high-impact 1.14.0
(https://github.com/wooorm/npm-high-impact, read on 24 December 2026), by Titus Wormer,
licence MIT. Changed: about 700 of the first 900 names. Parts of larger packages, such
as builds for one system, were left out.

The names after "added" are well known too, and were added by hand for Pharos.
"""

PYPI = frozenset(
    """
boto3 packaging typing-extensions certifi idna urllib3 charset-normalizer requests cryptography
pyyaml pluggy cffi python-dateutil pycparser pygments pydantic pydantic-core numpy click setuptools
anyio typing-inspection annotated-types pytest h11 iniconfig botocore six attrs markupsafe httpx
httpcore protobuf python-dotenv pyjwt s3transfer opentelemetry-api tzdata starlette pandas pillow
jinja2 uvicorn rpds-py jsonschema platformdirs referencing jsonschema-specifications pathspec
filelock jmespath markdown-it-py pip tomlkit rich fsspec mdurl annotated-doc multidict aiobotocore
yarl aiohttp fastapi websockets propcache python-multipart frozenlist sniffio pydantic-settings
aiosignal aiohappyeyeballs googleapis-common-protos tqdm pyasn1 pytz httpx2 truststore httpcore2
wrapt ruff google-auth lxml trove-classifiers jiter sqlalchemy scipy tenacity hatchling pyarrow
greenlet regex pyparsing psutil pyasn1-modules zipp openai watchfiles grpcio-status
importlib-metadata grpcio openpyxl et-xmlfile wheel soupsieve sse-starlette
opentelemetry-semantic-conventions coverage opentelemetry-sdk google-api-core mcp distro
beautifulsoup4 shellingham mypy-extensions typer docstring-parser dnspython huggingface-hub wcwidth
defusedxml editables networkx colorama uvloop cachetools opentelemetry-proto pytest-asyncio
proto-plus httptools fonttools requests-oauthlib oauthlib opentelemetry-exporter-otlp-proto-common
more-itertools pytest-cov tomli werkzeug redis hf-xet virtualenv sortedcontainers s3fs
exceptiongroup mako alembic msgpack opentelemetry-exporter-otlp-proto-http psycopg2-binary
cloudpickle distlib psycopg tiktoken threadpoolctl tabulate orjson tokenizers psycopg-binary
scikit-learn execnet pytest-xdist prompt-toolkit pypdf itsdangerous email-validator
requests-toolbelt anthropic joblib httpx-sse uv matplotlib mypy hpack h2 isodate hyperframe
python-discovery zstandard kiwisolver nodeenv tzlocal pymupdf xlsxwriter rsa contourpy azure-core
flask opentelemetry-instrumentation google-cloud-core cycler ruamel-yaml pyopenssl blinker sympy
websocket-client msal mpmath prometheus-client librt bcrypt google-crc32c pynacl jsonpointer
google-genai google-cloud-storage narwhals chardet google-cloud-bigquery jaraco-functools
google-resumable-media keyring onnxruntime xxhash flatbuffers langchain-core jaraco-classes
langchain docker authlib jeepney asgiref dill identify decorator secretstorage jaraco-context
pre-commit sentry-sdk asyncpg grpcio-tools cfgv mcp-types webencodings deprecated joserfc
python-docx traitlets toml backoff opentelemetry-util-http gitpython azure-identity rapidfuzz
ptyprocess playwright docutils uritemplate asn1crypto jsonpatch smmap msal-extensions aiofiles gitdb
pexpect pypdfium2 pytest-timeout opentelemetry-exporter-otlp-common python-pptx
google-api-python-client structlog executing sqlparse httplib2 fastjsonschema gunicorn
google-auth-httplib2 babel tornado markdown griffelib opentelemetry-exporter-otlp-proto-grpc brotli
pytest-json-ctrf tinycss2 pyzmq grpc-google-iam-v1 transformers google-auth-oauthlib ipython jedi
parso opentelemetry-exporter-http-transport xmltodict asttokens async-timeout ast-serialize
matplotlib-inline paramiko black watchdog azure-storage-blob pure-eval reportlab
snowflake-connector-python litellm cachecontrol stack-data beartype aioitertools pyee
python-json-logger pyproject-hooks cyclopts build jupyter-core pathable jsonschema-path nbformat
debugpy cython sqlglot jsonref croniter types-pyyaml lark langsmith pyperclip duckdb safetensors
isort rich-rst fastuuid slack-sdk jupyter-client uuid-utils loguru marshmallow py-key-value-aio
pytest-mock opentelemetry-instrumentation-asgi databricks-sdk xlrd nest-asyncio uncalled-for
google-cloud-aiplatform pycryptodome argon2-cffi-bindings awscli
opentelemetry-instrumentation-fastapi fastmcp lz4 awswrangler tomli-w pdfminer-six multiprocess
pymysql argon2-cffi setuptools-scm caio poetry-core rfc3339-validator fastmcp-slim kubernetes
text-unidecode openapi-pydantic graphql-core python-slugify aiofile pytokens types-requests
typedload aiosqlite semver pymupdf4llm deprecation ipython-pygments-lexers shapely termcolor
opentelemetry-instrumentation-requests cbor2 vcs-versioning faker hypothesis pymupdf-layout
mdit-py-plugins pymongo pdfplumber bleach invoke typing-inspect numba llvmlite mistune polars
opencv-python-headless wsproto types-protobuf requests-file responses comm arrow mccabe
langchain-protocol opentelemetry-instrumentation-httpx antlr4-python3-runtime ruamel-yaml-clib toolz
mmh3 ipykernel typeguard linkify-it-py polars-runtime-32 psycopg-pool durationpy scramp argcomplete
importlib-resources opentelemetry-exporter-otlp datasets markdownify botocore-stubs py4j nbclient
bracex cssselect2 pydantic-extra-types plotly nbconvert psycopg2 langgraph deepdiff smart-open
wcmatch jsonpath-ng types-s3transfer pandocfilters pycodestyle jupyterlab-pygments
google-cloud-secret-manager ormsgpack langgraph-sdk pyright torch pendulum backports-zstd textual
langgraph-checkpoint av click-plugins redshift-connector langgraph-prebuilt aiohttp-retry kombu
installer pg8000 pycryptodomex amqp billiard datadog requests-aws4auth msrest boolean-py dulwich
license-expression celery click-repl moto ty vine click-didyoumean flask-cors semantic-version
django humanize absl-py stripe zope-interface pyflakes types-toml simplejson phonenumbers
py-serializable dataclasses-json packageurl-python cyclonedx-python-lib prettytable pkginfo imageio
webcolors grpclib humanfriendly boto3-stubs posthog json-repair ijson json5 tree-sitter nltk pyspark
future filetype colorlog google-cloud-resource-manager types-certifi pytest-rerunfailures modal
olefile portalocker langchain-openai orderly-set fastapi-cli ddtrace py temporalio synchronicity
confluent-kafka opentelemetry-instrumentation-threading isoduration triton rich-toolkit fqdn
fakeredis pyphen pip-requirements-parser uri-template nh3 thrift pysocks nexus-rpc dateparser zopfli
weasyprint pyotp bytecode azure-keyvault-secrets pygithub google-cloud-pubsub poetry statsmodels
pgvector crashtest pydyf apscheduler limits qrcode grimp cleo lazy-loader async-lru omegaconf
nest-asyncio2 pip-api pip-audit inflection rfc3986-validator testcontainers altair ecdsa envier
langchain-text-splitters tldextract flake8 msgspec types-python-dateutil patsy peewee astroid
freezegun coloredlogs import-linter opentelemetry-instrumentation-logging tinyhtml5 trio
pytest-split opentelemetry-instrumentation-sqlalchemy pylint graphviz mypy-boto3-s3 hiredis
strands-agents stevedore genai-prices pymssql logfire-api ml-dtypes pycountry widgetsnbextension
databricks-sql-connector pydantic-ai-slim entrypoints lazy-object-proxy fastapi-cloud-cli
opentelemetry-instrumentation-dbapi pydantic-graph setproctitle jupyterlab-widgets azure-common
send2trash ipywidgets cattrs rignore jupyter-server google-cloud-firestore pytest-runner h5py
elasticsearch libcst amazon-ion opensearch-py pbs-installer cuda-bindings soundfile rfc3987-syntax
postgrest realtime storage3 google-cloud-appengine-logging supabase findpython pillow-heif fastar
backports-tarfile curl-cffi types-awscrt scikit-image dask snowballstemmer cuda-pathfinder
opencv-python terminado passlib tifffile graphene graphql-relay google-cloud-audit-log
langchain-google-vertexai google-cloud-logging click-option-group clickhouse-connect
py-partiql-parser respx fpdf2 cedarpy jupyter-events opentelemetry-instrumentation-wsgi jupyterlab
jupyter-server-terminals outcome aioboto3 gspread zeep supabase-auth partd fastavro locket
supabase-functions xgboost nodejs-wheel-binaries holidays pyroaring langfuse seaborn inflect
jupyterlab-server strenum bandit questionary pyodbc lupa notebook-shim python-jose notebook unidiff
imageio-ffmpeg opentelemetry-instrumentation-urllib3 sentencepiece overrides strictyaml bidict
pytesseract cramjam mlflow-skinny boltons djangorestframework pybreaker jupyter-lsp gcsfs
lazy-importer langchain-community mashumaro opentelemetry-instrumentation-django html5lib ujson
awscrt ply sqlmodel simple-websocket unidecode ninja dacite opentelemetry-instrumentation-psycopg2
selenium python-socketio python-engineio diff-cover glom cloudpathlib retry face db-dtypes diskcache
gevent ctranslate2 pytest-django yamllint einops oauth2client openapi-schema-validator
opentelemetry-instrumentation-redis cuda-toolkit appdirs aenum pytimeparse catalogue
openapi-spec-validator shortuuid opentelemetry-instrumentation-aiohttp-client uc-micro-py tblib
zope-event socksio dbt-adapters events google-re2 langchain-anthropic
opentelemetry-instrumentation-flask pyproj requirements-parser opentelemetry-instrumentation-urllib
griffe dbt-common pymdown-extensions types-pytz ordered-set mergedeep trio-websocket jsonconversion
retrying accelerate validators spacy python-magic parsedatetime srsly mysql-connector-python slowapi
murmurhash azure-mgmt-core thinc docopt blis magika factory-boy twilio cymem preshed delta-spark
dbt-core azure-monitor-opentelemetry-exporter lightgbm pyiceberg wasabi mlflow semgrep sendgrid
papermill pytest-metadata confection python-http-client agate weasel datadog-api-client
spacy-legacy spacy-loggers cssselect grpcio-health-checking markitdown yt-dlp leather
snowflake-sqlalchemy swifter django-cors-headers lxml-html-clean dbt-extractor elastic-transport
hvac faster-whisper types-setuptools dask-expr adal streamlit pandas-stubs sentence-transformers gql
pytest-env ansicolors cached-property fire maxminddb schema google-cloud-monitoring time-machine
ua-parser jupyter-builder configargparse rfc3986 emoji google-cloud-bigquery-storage
universal-pathlib pybase64 py-spy cchardet azure-storage-queue eval-type-backport types-jsonschema
maturin basedpyright imagesize levenshtein blake3 daff pydeck dbt-protos pdf2image oracledb oss2
pyrsistent azure-keyvault-keys mock pyarrow-hotfix fastcore snowplow-tracker simple-salesforce
sphinx uv-build msoffcrypto-tool pooch resolvelib openai-agents langchain-google-genai pywin32
opentelemetry-exporter-prometheus ua-parser-builtins wandb cfn-lint opentelemetry-distro pydot tld
opt-einsum texttable whitenoise azure-storage-file-datalake pybind11 mlflow-tracing requests-mock
mammoth great-expectations vulture slack-bolt hatch-vcs id genson torchvision aws-requests-auth
ghapi ansible-core rdflib alabaster firebase-admin ftfy pycares google-pasta cobble service-identity
jwcrypto flask-login cairosvg kafka-python cairocffi pathvalidate sphinxcontrib-jsmath oscrypto
py-cpuinfo datamodel-code-generator langcodes sphinxcontrib-serializinghtml immutabledict mkdocs
opentelemetry-instrumentation-botocore logfire courlan cmake sphinxcontrib-qthelp
sphinxcontrib-devhelp tensorboard ghp-import aiodns pbr sphinxcontrib-htmlhelp
sphinxcontrib-applehelp pyyaml-env-tag hydra-core azure-servicebus onnx htmldate tox cron-descriptor
skops tree-sitter-javascript flit-core natsort huey opentelemetry-propagator-aws-xray parse
trafilatura mkdocs-get-deps pyserial bs4 aws-xray-sdk django-filter formulaic progressbar2
langchain-classic python-utils pathlib-abc opentelemetry-instrumentation-grpc jira asyncssh
interface-meta deptry qdrant-client typer-slim pyclipper jsonpickle hyperlink python-hcl2
youtube-transcript-api ray django-stubs-ext rfc8785 drf-spectacular sagemaker pytest-html bitarray
mkdocs-material yfinance cronsim feedparser detect-installer trino nvidia-ml-py pydub
sqlalchemy-utils pyspnego prometheus-fastapi-instrumentator pypdf2 databricks-labs-blueprint ldap3
pyathena groq justext pandas-gbq python-levenshtein mkdocs-material-extensions dockerfile-parse
frozendict opentelemetry-resourcedetector-gcp tree-sitter-typescript backrefs readchar
""".split()
    # added
    + """
tensorflow keras ansible scrapy twisted bokeh gensim opencv-contrib-python pyinstaller pipenv
presidio-analyzer presidio-anonymizer nats-py cherrypy bottle fabric pymssql mysqlclient peft
pyside6 pyqt5 wxpython kivy pygame django-debug-toolbar hatch pdm virtualenvwrapper pipx nose nose2
autopep8 yapf pyautogui requests-html robotframework lightning pytorch-lightning diffusers ollama
llama-index chromadb gradio dash prophet catboost shap optuna sktime geopandas folium cartopy
""".split()
)

NPM = frozenset(
    """
semver minimatch ansi-styles debug brace-expansion lru-cache commander ms string-width picomatch
strip-ansi ansi-regex supports-color tslib @types/node chalk wrap-ansi emoji-regex balanced-match
type-fest ajv glob eslint-visitor-keys undici-types escape-string-regexp readable-stream react-is
source-map which json-schema-traverse entities p-limit color-name zod ignore color-convert
safe-buffer typescript iconv-lite esbuild yallist glob-parent find-up isexe mime-db postcss path-key
locate-path p-locate has-flag ws mime-types signal-exit js-yaml @babel/parser nanoid magic-string
yargs-parser agent-base yargs https-proxy-agent uuid @babel/types @jridgewell/trace-mapping
string_decoder argparse isarray content-type cliui js-tokens cross-spawn
@babel/helper-validator-identifier is-fullwidth-code-point @babel/code-frame
@jridgewell/sourcemap-codec whatwg-url shebang-regex picocolors undici webidl-conversions acorn
shebang-command pnpm cookie hasown tr46 detect-libc @babel/helper-string-parser path-to-regexp
globals @types/estree yaml json5 minipass resolve-from function-bind pretty-format @babel/generator
source-map-js resolve fast-deep-equal convert-source-map tinyglobby es-module-lexer negotiator
path-exists inherits fs-extra estree-walker graceful-fs @jridgewell/resolve-uri get-intrinsic
@babel/traverse es-errors fdir @babel/runtime caniuse-lite has-symbols gopd estraverse chokidar
@jridgewell/gen-mapping node-fetch statuses escalade punycode is-stream strip-json-comments
get-stream @babel/template readdirp es-define-property scheduler vite math-intrinsics
electron-to-chromium get-proto dotenv call-bind-apply-helpers dunder-proto browserslist path-scurry
yocto-queue node-releases eslint-scope y18n onetime qs @babel/core react jiti update-browserslist-db
side-channel baseline-browser-mapping is-glob @babel/helpers lightningcss camelcase buffer csstype
parse5 safer-buffer react-dom object-inspect jsesc http-errors once tinyexec execa jose base64-js
@typescript-eslint/types call-bound encodeurl form-data object-assign aria-query minimist
has-tostringtag @radix-ui/react-slot accepts @typescript-eslint/typescript-estree fast-uri
require-from-string @types/react open is-number type-is depd keyv is-core-module content-disposition
finalhandler fill-range espree util-deprecate get-caller-file ini universalify @opentelemetry/core
braces on-finished npm-run-path fresh send to-regex-range serve-static media-typer raw-body chai
mime fast-json-stable-stringify human-signals rimraf ipaddr.js strip-bom micromatch whatwg-mimetype
@radix-ui/react-primitive flatted gensync cookie-signature is-wsl esutils fast-glob uri-js eslint
imurmurhash http-proxy-agent @smithy/types pathe file-entry-cache body-parser ajv-formats
eventemitter3 @types/react-dom @typescript-eslint/utils lodash flat-cache is-docker std-env ci-info
bytes express setprototypeof range-parser diff @types/json-schema @standard-schema/spec
dom-accessibility-api callsites enhanced-resolve pako tough-cookie playwright-core esquery
require-directory concat-map path-parse tapable levn type-check esrecurse @jest/types parse-json
optionator natural-compare toidentifier fast-levenshtein strip-final-newline merge-descriptors
jsonfile prelude-ls import-fresh source-map-support vitest prettier is-plain-obj fastq
@aws-sdk/types deep-is postcss-selector-parser acorn-jsx escape-html @typescript-eslint/parser
mdn-data word-wrap tailwindcss tinyrainbow @eslint/js @opentelemetry/resources reusify
assertion-error make-dir normalize-path is-unicode-supported is-extglob etag ee-first css-tree
restore-cursor parent-module playwright cosmiconfig @typescript-eslint/eslint-plugin unpipe
ansi-escapes obug asynckit combined-stream slash cli-cursor ieee754 @nodelib/fs.walk
@nodelib/fs.scandir delayed-stream clsx @nodelib/fs.stat @eslint/core run-parallel domutils parseurl
is-arrayish kleur vary wrappy jest-worker lines-and-columns rolldown dequal queue-microtask
domhandler proxy-addr expect-type merge2 sharp retry @types/chai mkdirp tinybench saxes fflate
@sinclair/typebox call-bind proxy-from-env dom-serializer get-tsconfig buffer-from define-lazy-prop
rollup has-property-descriptors forwarded jsdom loose-envify @aws-sdk/core doctrine tsconfig-paths
cjs-module-lexer gaxios define-data-property tldts-core json-parse-even-better-errors
@opentelemetry/semantic-conventions html-encoding-sniffer jest-util extend ts-api-utils tar-stream
json-buffer data-urls which-typed-array object-keys lodash.merge log-symbols esprima
use-sync-external-store end-of-stream @opentelemetry/api indent-string tldts d3-array
define-properties @smithy/core chownr slice-ansi @noble/hashes domelementtype core-util-is split2
anymatch is-regex p-try rxjs xmlchars @floating-ui/dom xml-name-validator
@opentelemetry/instrumentation for-each schema-utils gcp-metadata w3c-xmlserializer
@floating-ui/core available-typed-arrays is-typed-array resolve-pkg-maps async htmlparser2 tsx
env-paths decimal.js why-is-node-running is-callable write-file-atomic mimic-fn axios
@floating-ui/utils is-promise google-auth-library follow-redirects sprintf-js xtend
@vitejs/plugin-react merge-stream data-uri-to-buffer kind-of lucide-react hosted-git-info
mute-stream ip-address strip-indent deepmerge jackspeak get-east-asian-width safe-regex-test
node-addon-api es-abstract foreground-child object.assign long @playwright/test ora sax d3-shape
@ungap/structured-clone marked arg path-is-absolute prop-types error-ex is-symbol d3-path protobufjs
fs.realpath process-nextick-args xmlbuilder regexp.prototype.flags internal-slot jws cors
@isaacs/cliui path-type is-string internmap which-boxed-primitive es-to-primitive
@tailwindcss/oxide functions-have-names eventsource-parser pify bl has-proto web-streams-polyfill
@tailwindcss/node html-escaper pure-rand @testing-library/dom date-fns postgres-array clone
css-select postcss-value-parser which-collection pg-protocol router cli-spinners axe-core sisteransi
ecdsa-sig-formatter tar pump figures eslint-plugin-react-hooks dayjs tmp typescript-eslint terser
jsonc-parser import-in-the-middle lz-string colorette d3-interpolate events confbox
binary-extensions unist-util-visit tiny-invariant fast-xml-parser @grpc/proto-loader pg-types
d3-color hono pngjs globby buffer-crc32 istanbul-lib-instrument cli-width event-target-shim
d3-format tailwind-merge minizlib cssesc abort-controller css-what eastasianwidth symbol-tree
siginfo node-domexception react-refresh eventsource lilconfig is-binary-path pirates d3-time
lodash.isplainobject nopt set-cookie-parser @sentry/core @ai-sdk/provider d3-timer @pkgjs/parseargs
acorn-walk dompurify vfile-message d3-time-format istanbul-lib-coverage pg @types/pg nth-check
mimic-response d3-scale pg-connection-string property-information @hono/node-server
@sindresorhus/is strnum redent @inquirer/core @next/env p-map bowser @testing-library/jest-dom
abbrev is-plain-object vfile default-browser shell-quote istanbul-reports whatwg-encoding
express-rate-limit @tanstack/query-core jest-diff object.values micromark hookified d3-ease
@testing-library/react array-includes istanbul-lib-report boolbase aria-hidden
@radix-ui/react-dialog @rollup/pluginutils destroy react-remove-scroll pg-pool @octokit/types
zod-to-json-schema ast-types
prompts immer safe-stable-stringify fetch-blob bundle-name pkg-types archiver-utils decamelize
bignumber.js @octokit/openapi-types devlop dedent core-js zustand zwitch unified use-sidecar
formdata-polyfill reselect lodash.isboolean @modelcontextprotocol/sdk cssstyle pkce-challenge
@colors/colors next jest-mock utils-merge @xmldom/xmldom leven process-warning regenerator-runtime
@testing-library/user-event object.entries @types/express chardet @tanstack/react-query
@sinonjs/fake-timers object-hash setimmediate @grpc/grpc-js jwa pino-abstract-transport es-toolkit
bail is-obj is-path-inside unplugin json-schema
""".split()
    # added
    + """
vue angular jquery moment request webpack webpack-cli bootstrap nodemailer mongoose mongodb mysql
mysql2 sqlite3 better-sqlite3 electron socket.io socket.io-client redux react-redux react-router
react-router-dom gulp grunt cross-env nodemon ts-node jest mocha sinon cypress puppeteer cheerio
passport jsonwebtoken bcrypt bcryptjs helmet morgan winston pino joi yup lodash-es underscore
bluebird ramda superagent got node-sass sass less autoprefixer babel-cli babel-core @babel/cli
@babel/preset-env @angular/core @angular/cli svelte @sveltejs/kit nuxt gatsby three d3 chart.js
concurrently husky lint-staged lerna turbo nx pm2 serve http-server create-react-app create-vite
create-next-app prisma @prisma/client sequelize typeorm knex ioredis redis kafkajs amqplib aws-sdk
@aws-sdk/client-s3 firebase firebase-admin stripe openai @anthropic-ai/sdk langchain
@langchain/core graphql @apollo/client apollo-server fastify koa mariadb mssql tedious
node-gyp ethers web3 colors faker event-stream
""".split()
)
