
# Buscador y visor de imágenes NASA

Aplicación de escritorio desarrollada en Go que permite buscar imágenes en la biblioteca multimedia de la NASA, descargar el archivo original y visualizarlo mediante Windows Forms.

El programa utiliza la API pública de [NASA Image and Video Library](https://images.nasa.gov/docs/images.nasa.gov_api_docs.pdf). No necesita una clave de API.

## Funcionalidades

- Busca contenido mediante `https://images-api.nasa.gov/search`.
- Restringe los resultados a recursos con `media_type=image`.
- Obtiene el manifiesto del primer resultado mediante `/asset/{nasa_id}`.
- Selecciona únicamente originales servidos por HTTPS desde `images-assets.nasa.gov`.
- Comprueba el formato real de la imagen antes de guardarla.
- Admite archivos JPEG, PNG y GIF.
- Conserva sin recodificar los bytes de la imagen original.
- Guarda las respuestas JSON de búsqueda y del manifiesto.
- Sustituye caracteres no permitidos por Windows en los nombres de archivo.
- Muestra la imagen en una ventana de Windows Forms.
- Ajusta proporcionalmente las imágenes que superan el área disponible de la pantalla.
- Muestra dimensiones originales, área de visualización y porcentaje de escala.
- Incluye un buscador dentro de la ventana para realizar nuevas consultas.
- Mantiene la imagen anterior cuando una nueva búsqueda falla.

## Requisitos

- Windows 10 u 11.
- Go instalado y disponible desde la terminal.
- Windows PowerShell con soporte para Windows Forms y System.Drawing.
- Conexión a Internet.

El proyecto utiliza exclusivamente la biblioteca estándar de Go y no requiere instalar dependencias adicionales.

## Instalación

Clona el repositorio y entra en su carpeta:

```powershell
git clone https://github.com/Fercharicastillo/nasa-image-search-go.git
cd nasa-image-search-go
```

## Ejecución

Realiza una búsqueda inicial con la opción `-buscar`:

```powershell
go run . -buscar "apollo 11"
```

También puedes utilizar otros términos:

```powershell
go run . -buscar "orion nebula"
```

El programa descargará el primer original compatible, guardará sus metadatos y abrirá el visor. Desde la parte superior de la ventana podrás escribir otra consulta y pulsar **Buscar** o Enter.

## Archivos generados

Las imágenes y las respuestas JSON se guardan automáticamente en `descargas`.

El nombre de la imagen sigue este formato:

```text
TITULO_AAAA.MM.DD_SEGUNDOS_NANOSEGUNDOS.extension
```

Ejemplo:

```text
Orion Nebula_2026.12.03_46_021843800.jpg
```

Para cada imagen también se generan:

```text
TITULO_AAAA.MM.DD_SEGUNDOS_NANOSEGUNDOS_search.json
TITULO_AAAA.MM.DD_SEGUNDOS_NANOSEGUNDOS_asset.json
```

La carpeta `descargas` está excluida del repositorio mediante `.gitignore`.

## Visor de imágenes

El visor se ejecuta mediante PowerShell y Windows Forms. La ventana utiliza el título recibido desde el JSON de NASA y se adapta a las dimensiones de la imagen.

Si la imagen supera el área útil de la pantalla, se reduce solo para su visualización. El archivo original guardado no se redimensiona ni se modifica.

El visor informa:

- Dimensiones originales en píxeles.
- Área utilizada para mostrar la imagen.
- Porcentaje de escala aplicado.

## Manejo de errores

La aplicación informa, entre otros, los siguientes problemas:

- Consulta vacía o sin resultados.
- Fallos de conexión, DNS o tiempo de espera.
- Respuestas HTTP incorrectas.
- JSON inválido o incompleto.
- Manifiesto sin un recurso original.
- Enlaces inseguros o pertenecientes a otro dominio.
- Redirecciones fuera de HTTPS o de `images-assets.nasa.gov`.
- Formatos distintos de JPEG, PNG o GIF.
- Errores al crear, escribir o renombrar archivos.
- Fallos al iniciar PowerShell o Windows Forms.

Los archivos temporales se eliminan cuando una operación controlada no puede completarse.

## Estructura del proyecto

```text
nasa-image-search-go/
├── .gitignore
├── README.md
├── go.mod
├── main.go
└── descargas/       # Creada y utilizada durante la ejecución
```

## API utilizada

- Documentación: [images.nasa.gov API Documentation](https://images.nasa.gov/docs/images.nasa.gov_api_docs.pdf)
- Búsqueda: `https://images-api.nasa.gov/search`
- Manifiesto: `https://images-api.nasa.gov/asset/{nasa_id}`

## Contribuciones

Las sugerencias y mejoras son bienvenidas. Puedes crear un *issue* o enviar un *pull request* desde GitHub.
