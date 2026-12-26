# FileUpload

FileUpload is an advanced uploader with dragdrop support, multi file uploads, auto uploading, progress tracking and validations.

## Import

```typescript
import { FileUploadModule, FileUpload, FileContent } from '@openng/optimus-ui/fileupload';
```

## Basic

FileUpload basic mode provides a simpler UI as an alternative to default advanced mode.

```typescript
import { Component, inject } from '@angular/core';
import { ButtonModule } from '@openng/optimus-ui/button';
import { FileUploadModule } from '@openng/optimus-ui/fileupload';
import { ToastModule } from '@openng/optimus-ui/toast';
import { MessageService } from '@openng/optimus-ui/api';

interface UploadEvent {
    originalEvent: Event;
    files: File[];
}

@Component({
    template: `
        <p-toast />
        <div class="card flex flex-wrap gap-6 items-center justify-between">
            <p-fileupload #fu mode="basic" chooseLabel="Choose" chooseIcon="pi pi-upload" name="demo[]" url="https://optimus.openng.org/api/upload" accept="image/*" maxFileSize="1000000" (onUpload)="onUpload($event)" />
            <p-button label="Upload" (onClick)="fu.upload()" severity="secondary" />
        </div>
    `,
    standalone: true,
    imports: [ButtonModule, FileUploadModule, ToastModule],
    providers: [MessageService]
})
export class FileuploadBasicDemo {
    private messageService = inject(MessageService);

    onUpload(event: UploadEvent) {
        this.messageService.add({ severity: 'info', summary: 'Success', detail: 'File Uploaded with Basic Mode' });
    }
}
```

## Auto

When auto property is enabled, a file gets uploaded instantly after selection.

```typescript
import { Component, inject } from '@angular/core';
import { FileUploadModule } from '@openng/optimus-ui/fileupload';
import { ToastModule } from '@openng/optimus-ui/toast';
import { MessageService } from '@openng/optimus-ui/api';

interface UploadEvent {
    originalEvent: Event;
    files: File[];
}

@Component({
    template: `
        <div class="card flex justify-center">
            <p-toast />
            <p-fileupload mode="basic" name="demo[]" chooseIcon="pi pi-upload" url="https://optimus.openng.org/api/upload" accept="image/*" maxFileSize="1000000" (onUpload)="onBasicUploadAuto($event)" [auto]="true" chooseLabel="Browse" />
        </div>
    `,
    standalone: true,
    imports: [FileUploadModule, ToastModule],
    providers: [MessageService]
})
export class FileuploadAutoDemo {
    private messageService = inject(MessageService);

    onBasicUploadAuto(event: UploadEvent) {
        this.messageService.add({ severity: 'info', summary: 'Success', detail: 'File Uploaded with Auto Mode' });
    }
}
```

## Advanced

Advanced uploader provides dragdrop support, multi file uploads, auto uploading, progress tracking and validations.

```typescript
import { Component, inject } from '@angular/core';
import { FileUploadModule } from '@openng/optimus-ui/fileupload';
import { ToastModule } from '@openng/optimus-ui/toast';
import { MessageService } from '@openng/optimus-ui/api';

interface UploadEvent {
    originalEvent: Event;
    files: File[];
}

@Component({
    template: `
        <div class="card">
            <p-toast />
            <p-fileupload name="demo[]" url="https://optimus.openng.org/api/upload" (onUpload)="onUpload($event)" [multiple]="true" accept="image/*" maxFileSize="1000000" mode="advanced">
                <ng-template #empty>
                    <div>Drag and drop files to here to upload.</div>
                </ng-template>
            </p-fileupload>
        </div>
    `,
    standalone: true,
    imports: [FileUploadModule, ToastModule],
    providers: [MessageService]
})
export class FileuploadAdvancedDemo {
    private messageService = inject(MessageService);
    uploadedFiles: any[] = [];

    onUpload(event: UploadEvent) {
        for (let file of event.files) {
            this.uploadedFiles.push(file);
        }
        
        this.messageService.add({ severity: 'info', summary: 'File Uploaded', detail: '' });
    }
}
```

## Template

```typescript
import { Component, inject } from '@angular/core';
import { BadgeModule } from '@openng/optimus-ui/badge';
import { ButtonModule } from '@openng/optimus-ui/button';
import { FileUploadModule } from '@openng/optimus-ui/fileupload';
import { ProgressBarModule } from '@openng/optimus-ui/progressbar';
import { ToastModule } from '@openng/optimus-ui/toast';
import { Optimus } from '@openng/optimus-ui/config';
import { MessageService } from '@openng/optimus-ui/api';

@Component({
    template: `
        <app-docsectiontext>
            <p>
                Uploader UI is customizable using a ng-template called <i>file</i> that gets the <a href="https://www.w3.org/TR/FileAPI/">File</a> instance as the implicit variable. Second ng-template named <i>content</i> can be used to place custom
                content inside the content section which would be useful to implement a user interface to manage the uploaded files such as removing them. This template gets the selected files as the implicit variable. Third and final ng-template
                option is <i>toolbar</i> to display custom content at toolbar.
            </p></app-docsectiontext
        >
        <div class="card">
            <p-toast />
            <p-fileupload name="myfile[]" url="https://optimus.openng.org/api/upload" [multiple]="true" accept="image/*" maxFileSize="1000000" (onUpload)="onTemplatedUpload()" (onSelect)="onSelectedFiles($event)">
                <ng-template #header let-files let-chooseCallback="chooseCallback" let-clearCallback="clearCallback" let-uploadCallback="uploadCallback">
                    <div class="flex flex-wrap justify-between items-center flex-1 gap-4">
                        <div class="flex gap-2">
                            <p-button (onClick)="choose($event, chooseCallback)" icon="pi pi-images" [rounded]="true" [outlined]="true" />
                            <p-button (onClick)="uploadEvent(uploadCallback)" icon="pi pi-cloud-upload" [rounded]="true" [outlined]="true" severity="success" [disabled]="!files || files.length === 0" />
                            <p-button (onClick)="clearCallback()" icon="pi pi-times" [rounded]="true" [outlined]="true" severity="danger" [disabled]="!files || files.length === 0" />
                        </div>
                        <p-progressbar [value]="totalSizePercent" [showValue]="false" class="w-full" class="md:w-20rem h-1 w-full md:ml-auto">
                            <span class="whitespace-nowrap">{{ totalSize }}B / 1Mb</span>
                        </p-progressbar>
                    </div>
                </ng-template>
                <ng-template #content let-files let-uploadedFiles="uploadedFiles" let-removeFileCallback="removeFileCallback" let-removeUploadedFileCallback="removeUploadedFileCallback">
                    <div class="flex flex-col gap-8 pt-4">
                        <div *ngIf="files?.length > 0">
                            <h5>Pending</h5>
                            <div class="flex flex-wrap gap-4">
                                <div *ngFor="let file of files; let i = index" class="p-8 rounded-border flex flex-col border border-surface items-center gap-4">
                                    <div>
                                        <img role="presentation" [alt]="file.name" [src]="file.objectURL" width="100" height="50" />
                                    </div>
                                    <span class="font-semibold text-ellipsis max-w-60 whitespace-nowrap overflow-hidden">{{ file.name }}</span>
                                    <div>{{ formatSize(file.size) }}</div>
                                    <p-badge value="Pending" severity="warn" />
                                    <p-button icon="pi pi-times" (click)="onRemoveTemplatingFile($event, file, removeFileCallback, index)" [outlined]="true" [rounded]="true" severity="danger" />
                                </div>
                            </div>
                        </div>
                        <div *ngIf="uploadedFiles?.length > 0">
                            <h5>Completed</h5>
                            <div class="flex flex-wrap gap-4">
                                <div *ngFor="let file of uploadedFiles; let i = index" class="card m-0 px-12 flex flex-col border border-surface items-center gap-4">
                                    <div>
                                        <img role="presentation" [alt]="file.name" [src]="file.objectURL" width="100" height="50" />
                                    </div>
                                    <span class="font-semibold text-ellipsis max-w-60 whitespace-nowrap overflow-hidden">{{ file.name }}</span>
                                    <div>{{ formatSize(file.size) }}</div>
                                    <p-badge value="Completed" class="mt-4" severity="success" />
                                    <p-button icon="pi pi-times" (onClick)="removeUploadedFileCallback(index)" [outlined]="true" [rounded]="true" severity="danger" />
                                </div>
                            </div>
                        </div>
                    </div>
                </ng-template>
                <ng-template #file></ng-template>
                <ng-template #empty>
                    <div class="flex items-center justify-center flex-col">
                        <i class="pi pi-cloud-upload !border-2 !rounded-full !p-8 !text-4xl !text-muted-color"></i>
                        <p class="mt-6 mb-0">Drag and drop files to here to upload.</p>
                    </div>
                </ng-template>
            </p-fileupload>
        </div>
    `,
    standalone: true,
    imports: [BadgeModule, ButtonModule, FileUploadModule, ProgressBarModule, ToastModule],
    providers: [MessageService]
})
export class FileuploadTemplateDemo {
    private messageService = inject(MessageService);
    files: any[] = [];
    totalSize: number = 0;
    totalSizePercent: number = 0;

    choose(event, callback) {
        callback();
    }

    onRemoveTemplatingFile(event, file, removeFileCallback, index) {
        removeFileCallback(event, index);
        this.totalSize -= parseInt(this.formatSize(file.size));
        this.totalSizePercent = this.totalSize / 10;
    }

    onClearTemplatingUpload(clear) {
        clear();
        this.totalSize = 0;
        this.totalSizePercent = 0;
    }

    onTemplatedUpload() {
        this.messageService.add({ severity: 'info', summary: 'Success', detail: 'File Uploaded', life: 3000 });
    }

    onSelectedFiles(event) {
        this.files = event.currentFiles;
        this.files.forEach((file) => {
            this.totalSize += parseInt(this.formatSize(file.size));
        });
        this.totalSizePercent = this.totalSize / 10;
    }

    uploadEvent(callback) {
        callback();
    }

    formatSize(bytes) {
        const k = 1024;
        const dm = 3;
        const sizes = this.config.translation.fileSizeTypes;
        if (bytes === 0) {
            return `0 ${sizes[0]}`;
        }
        
        const i = Math.floor(Math.log(bytes) / Math.log(k));
        const formattedSize = parseFloat((bytes / Math.pow(k, i)).toFixed(dm));
        
        return `${formattedSize} ${sizes[i]}`;
    }
}
```

## Accessibility

Screen Reader FileUpload uses a hidden native input element with type="file" for screen readers. Keyboard Support Interactive elements of the uploader are buttons, visit the Button accessibility section for more information.

## Custom

FileUpload basic mode provides a simpler UI as an alternative to default advanced mode.

```typescript
import { Component, inject } from '@angular/core';
import { FileUploadModule } from '@openng/optimus-ui/fileupload';
import { ToastModule } from '@openng/optimus-ui/toast';
import { MessageService } from '@openng/optimus-ui/api';

@Component({
    template: `
        <div class="card flex justify-center">
            <p-toast></p-toast>
            <p-fileupload name="myfile[]" [customUpload]="true" (uploadHandler)="customUploader($event)"></p-fileupload>
        </div>
    `,
    standalone: true,
    imports: [FileUploadModule, ToastModule],
    providers: [MessageService]
})
export class FileuploadCustomDemo {
    private messageService = inject(MessageService);

    async customUploader(event) {
        const file = event.files[0];
        const reader = new FileReader();
        let blob = await fetch(file.objectURL).then((r) => r.blob()); //blob:url
        
        reader.readAsDataURL(blob);
        
        reader.onloadend = function () {
            const base64data = reader.result;
        };
        
        this.messageService.add({ severity: 'info', summary: 'Success', detail: 'File Uploaded with Basic Mode' });
    }
}
```

## API

### FileUpload

Selector: `p-fileupload, p-fileUpload` · Component, standalone

FileUpload is an advanced uploader with dragdrop support, multi file uploads, auto uploading, progress tracking and validations.

#### Inputs

| Name | Type | Default | Description |
|---|---|---|---|
| `accept` | `string \| undefined` | - | Comma-separated list of pattern to restrict the allowed file types. Can be any combination of either the MIME types (such as "image/*") or the file extensions (such as ".jpg"). |
| `auto` | `boolean \| undefined` | - | When enabled, upload begins automatically after selection is completed. |
| `cancelButtonProps` | `ButtonProps` | `{ severity: 'secondary' }` | Used to pass all properties of the ButtonProps to the cancel button inside the component. |
| `cancelIcon` | `string \| undefined` | - | Icon of the cancel button. |
| `cancelLabel` | `string \| undefined` | - | Label of the cancel button. Defaults to Optimus Locale configuration. |
| `cancelStyleClass` | `string \| undefined` | - | Style class of the cancel button. |
| `chooseButtonProps` | `ButtonProps` | - | Used to pass all properties of the ButtonProps to the choose button inside the component. |
| `chooseIcon` | `string \| undefined` | - | Icon of the choose button. |
| `chooseLabel` | `string \| undefined` | - | Label of the choose button. Defaults to Optimus Locale configuration. |
| `chooseStyleClass` | `string \| undefined` | - | Style class of the choose button. |
| `customUpload` | `boolean \| undefined` | - | Whether to use the default upload or a manual implementation defined in uploadHandler callback. Defaults to Optimus Locale configuration. |
| `disabled` | `boolean \| undefined` | - | Disables the upload functionality. |
| `dt` | `Object \| undefined` | - | Defines scoped design tokens of the component. |
| `fileLimit` | `number \| undefined` | - | Maximum number of files that can be uploaded. |
| `files` | `File[]` | - | - |
| `headers` | `HttpHeaders \| undefined` | - | HttpHeaders class represents the header configuration options for an HTTP request. |
| `invalidFileLimitMessageDetail` | `string` | `'limit is {0} at most.'` | Detail message of the invalid file type. |
| `invalidFileLimitMessageSummary` | `string` | `'Maximum number of files exceeded, '` | Summary message of the invalid file type. |
| `invalidFileSizeMessageDetail` | `string` | `'maximum upload size is {0}.'` | Detail message of the invalid file size. |
| `invalidFileSizeMessageSummary` | `string` | `'{0}: Invalid file size, '` | Summary message of the invalid file size. |
| `invalidFileTypeMessageDetail` | `string` | `'allowed file types: {0}.'` | Detail message of the invalid file type. |
| `invalidFileTypeMessageSummary` | `string` | `'{0}: Invalid file type, '` | Summary message of the invalid file type. |
| `maxFileSize` | `number \| undefined` | - | Maximum file size allowed in bytes. |
| `method` | `"post" \| "put"` | `'post'` | HTTP method to send the files to the url such as "post" and "put". |
| `mode` | `"advanced" \| "basic"` | `'advanced'` | Defines the UI of the component. |
| `multiple` | `boolean \| undefined` | - | Used to select multiple files at once from file dialog. |
| `name` | `string \| undefined` | - | Name of the request parameter to identify the files at backend. |
| `previewWidth` | `number` | `50` | Width of the image thumbnail in pixels. |
| `pt` | `FileUploadPassThrough` | - | Used to pass attributes to DOM elements inside the component. |
| `ptOptions` | `PassThroughOptions \| undefined` | - | Used to configure passthrough(pt) options of the component. |
| `removeStyleClass` | `string \| undefined` | - | Style class of the remove button. |
| `showCancelButton` | `boolean` | `true` | Whether to show the cancel button. |
| `showUploadButton` | `boolean` | `true` | Whether to show the upload button. |
| `style` | `{ [klass: string]: any; } \| null \| undefined` | - | Inline style of the element. |
| `styleClass` | `string \| undefined` | - | Class of the element. |
| `unstyled` | `boolean \| undefined` | - | Indicates whether the component should be rendered without styles. |
| `uploadButtonProps` | `ButtonProps` | `{ severity: 'secondary' }` | Used to pass all properties of the ButtonProps to the upload button inside the component. |
| `uploadIcon` | `string \| undefined` | - | Icon of the upload button. |
| `uploadLabel` | `string \| undefined` | - | Label of the upload button. Defaults to Optimus Locale configuration. |
| `uploadStyleClass` | `string \| undefined` | - | Style class of the upload button. |
| `url` | `string \| undefined` | - | Remote url to upload the files. |
| `withCredentials` | `boolean \| undefined` | - | Cross-site Access-Control requests should be made using credentials such as cookies, authorization headers or TLS client certificates. |

#### Outputs

| Name | Payload | Description |
|---|---|---|
| `onBeforeUpload` | `FileBeforeUploadEvent` | Callback to invoke before file upload is initialized. |
| `onClear` | `Event` | Callback to invoke when files in queue are removed without uploading using clear all button. |
| `onError` | `FileUploadErrorEvent` | Callback to invoke if file upload fails. |
| `onImageError` | `Event` | This event is triggered if an error occurs while loading an image file. |
| `onProgress` | `FileProgressEvent` | Callback to invoke when files are being uploaded. |
| `onRemove` | `FileRemoveEvent` | Callback to invoke when a file is removed without uploading using clear button of a file. |
| `onRemoveUploadedFile` | `RemoveUploadedFileEvent` | This event is triggered if an error occurs while loading an image file. |
| `onSelect` | `FileSelectEvent` | Callback to invoke when files are selected. |
| `onSend` | `FileSendEvent` | An event indicating that the request was sent to the server. Useful when a request may be retried multiple times, to distinguish between retries on the final event stream. |
| `onUpload` | `FileUploadEvent` | Callback to invoke when file upload is complete. |
| `uploadHandler` | `FileUploadHandlerEvent` | Callback to invoke in custom upload mode to upload the files manually. |

#### Templates

Define with `<ng-template #name let-context>` inside the `p-fileupload` element.

| Name | Context | Description |
|---|---|---|
| `file` | - | Custom file template. |
| `header` | `FileUploadHeaderTemplateContext` | Custom header template. |
| `content` | `FileUploadContentTemplateContext` | Custom content template. |
| `toolbar` | - | Custom toolbar template. |
| `chooseicon` | - | Custom choose icon template. |
| `filelabel` | `FileUploadFileLabelTemplateContext` | Custom file label template. |
| `uploadicon` | - | Custom upload icon template. |
| `cancelicon` | - | Custom cancel icon template. |
| `empty` | - | Custom empty state template. |

#### Methods

| Name | Parameters | Returns | Description |
|---|---|---|---|
| `uploader` | - | `void` | Uploads the selected files. |
| `clear` | - | `void` | Clears the files list. |
| `remove` | `event: Event`, `index: number` | `void` | Removes a single file. |
| `removeUploadedFile` | `index: number` | `void` | Removes uploaded file. |

### FileContent

Selector: `[pFileContent]` · Component, standalone

#### Inputs

| Name | Type | Default | Description |
|---|---|---|---|
| `badgeSeverity` | `"success" \| "info" \| "warn" \| "danger" \| "secondary" \| "contrast"` | `'warn'` | - |
| `badgeValue` | `string \| undefined` | - | - |
| `dt` | `Object \| undefined` | - | Defines scoped design tokens of the component. |
| `fileRemoveIconTemplate` | `any` | - | - |
| `files` | `any` | - | - |
| `previewWidth` | `number` | `50` | - |
| `pt` | `any` | - | Used to pass attributes to DOM elements inside the component. |
| `ptOptions` | `PassThroughOptions \| undefined` | - | Used to configure passthrough(pt) options of the component. |
| `unstyled` | `boolean \| undefined` | - | Indicates whether the component should be rendered without styles. |

#### Outputs

| Name | Payload | Description |
|---|---|---|
| `onRemove` | `any` | - |

## Pass Through Options

| Name | Type | Description |
|---|---|---|
| `host` | `PassThroughOption<HTMLElement, I>` | Used to pass attributes to the host's DOM element. |
| `root` | `PassThroughOption<HTMLDivElement, I>` | Used to pass attributes to the root's DOM element. |
| `input` | `PassThroughOption<HTMLInputElement, I>` | Used to pass attributes to the input's DOM element. |
| `header` | `PassThroughOption<HTMLDivElement, I>` | Used to pass attributes to the header's DOM element. |
| `pcChooseButton` | `ButtonPassThrough` | Used to pass attributes to the choose button component. |
| `pcUploadButton` | `ButtonPassThrough` | Used to pass attributes to the upload button component. |
| `pcCancelButton` | `ButtonPassThrough` | Used to pass attributes to the cancel button component. |
| `content` | `PassThroughOption<HTMLDivElement, I>` | Used to pass attributes to the content's DOM element. |
| `pcProgressBar` | `ProgressBarPassThrough` | Used to pass attributes to the progress bar component. |
| `pcMessage` | `MessagePassThrough` | Used to pass attributes to the message component. |
| `fileList` | `PassThroughOption<HTMLDivElement, I>` | Used to pass attributes to the file list's DOM element. |
| `file` | `PassThroughOption<HTMLDivElement, I>` | Used to pass attributes to the file's DOM element. |
| `fileThumbnail` | `PassThroughOption<HTMLImageElement, I>` | Used to pass attributes to the file thumbnail's DOM element. |
| `fileInfo` | `PassThroughOption<HTMLDivElement, I>` | Used to pass attributes to the file info's DOM element. |
| `fileName` | `PassThroughOption<HTMLDivElement, I>` | Used to pass attributes to the file name's DOM element. |
| `fileSize` | `PassThroughOption<HTMLSpanElement, I>` | Used to pass attributes to the file size's DOM element. |
| `pcFileBadge` | `BadgePassThrough` | Used to pass attributes to the file badge component. |
| `fileActions` | `PassThroughOption<HTMLDivElement, I>` | Used to pass attributes to the file actions's DOM element. |
| `pcFileRemoveButton` | `ButtonPassThrough` | Used to pass attributes to the file remove button component. |
| `basicContent` | `PassThroughOption<HTMLDivElement, I>` | Used to pass attributes to the basic content's DOM element. |
| `empty` | `PassThroughOption<HTMLElement, I>` | Used to pass attributes to the empty's DOM element. |

## Theming

### CSS Classes

| Class | Description |
|---|---|
| `p-fileupload` | Class name of the root element |
| `p-fileupload-header` | Class name of the header element |
| `p-fileupload-choose-button` | Class name of the choose button element |
| `p-fileupload-upload-button` | Class name of the upload button element |
| `p-fileupload-cancel-button` | Class name of the cancel button element |
| `p-fileupload-content` | Class name of the content element |
| `p-fileupload-file-list` | Class name of the file list element |
| `p-fileupload-file` | Class name of the file element |
| `p-fileupload-file-thumbnail` | Class name of the file thumbnail element |
| `p-fileupload-file-info` | Class name of the file info element |
| `p-fileupload-file-name` | Class name of the file name element |
| `p-fileupload-file-size` | Class name of the file size element |
| `p-fileupload-file-badge` | Class name of the file badge element |
| `p-fileupload-file-actions` | Class name of the file actions element |
| `p-fileupload-file-remove-button` | Class name of the file remove button element |
| `p-fileupload-basic-content` | Class name of the content in basic mode |

### Design Tokens

| Token | CSS Variable | Description |
|---|---|---|
| `fileupload.background` | `--p-fileupload-background` | Background of root |
| `fileupload.border.color` | `--p-fileupload-border-color` | Border color of root |
| `fileupload.color` | `--p-fileupload-color` | Color of root |
| `fileupload.border.radius` | `--p-fileupload-border-radius` | Border radius of root |
| `fileupload.transition.duration` | `--p-fileupload-transition-duration` | Transition duration of root |
| `fileupload.header.background` | `--p-fileupload-header-background` | Background of header |
| `fileupload.header.color` | `--p-fileupload-header-color` | Color of header |
| `fileupload.header.padding` | `--p-fileupload-header-padding` | Padding of header |
| `fileupload.header.border.color` | `--p-fileupload-header-border-color` | Border color of header |
| `fileupload.header.border.width` | `--p-fileupload-header-border-width` | Border width of header |
| `fileupload.header.border.radius` | `--p-fileupload-header-border-radius` | Border radius of header |
| `fileupload.header.gap` | `--p-fileupload-header-gap` | Gap of header |
| `fileupload.content.highlight.border.color` | `--p-fileupload-content-highlight-border-color` | Highlight border color of content |
| `fileupload.content.padding` | `--p-fileupload-content-padding` | Padding of content |
| `fileupload.content.gap` | `--p-fileupload-content-gap` | Gap of content |
| `fileupload.file.padding` | `--p-fileupload-file-padding` | Padding of file |
| `fileupload.file.gap` | `--p-fileupload-file-gap` | Gap of file |
| `fileupload.file.border.color` | `--p-fileupload-file-border-color` | Border color of file |
| `fileupload.file.info.gap` | `--p-fileupload-file-info-gap` | Info gap of file |
| `fileupload.file.list.gap` | `--p-fileupload-file-list-gap` | Gap of file list |
| `fileupload.progressbar.height` | `--p-fileupload-progressbar-height` | Height of progressbar |
| `fileupload.basic.gap` | `--p-fileupload-basic-gap` | Gap of basic |
