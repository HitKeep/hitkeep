# InputNumber

InputNumber is an input component to provide numerical input.

## Import

```typescript
import { InputNumberModule, InputNumber } from '@openng/optimus-ui/inputnumber';
```

## Numerals

InputNumber is used as a controlled input with ngModel property. The decimal separator can only be typed when maxFractionDigits is greater than 0. Without it, InputNumber accepts integers only, even with mode="decimal" . Use minFractionDigits to pad the displayed value with trailing zeros.

```typescript
import { Component } from '@angular/core';
import { FormsModule } from '@angular/forms';
import { InputNumberModule } from '@openng/optimus-ui/inputnumber';

@Component({
    template: `
        <p-fluid class="card flex flex-wrap gap-4">
            <div class="flex-auto">
                <label class="mb-2 font-bold block" for="integeronly">Integer Only</label>
                <p-inputnumber inputId="integeronly" [(ngModel)]="value1" />
            </div>
            <div class="flex-auto">
                <label class="mb-2 font-bold block" for="withoutgrouping">Without Grouping</label>
                <p-inputnumber [(ngModel)]="value2" mode="decimal" inputId="withoutgrouping" [useGrouping]="false" />
            </div>
            <div class="flex-auto">
                <label class="mb-2 font-bold block" for="minmaxfraction">Min-Max Fraction Digits</label>
                <p-inputnumber [(ngModel)]="value3" inputId="minmaxfraction" mode="decimal" [minFractionDigits]="2" [maxFractionDigits]="5" />
            </div>
            <div class="flex-auto">
                <label class="mb-2 font-bold block" for="minmax">Min-Max Boundaries</label>
                <p-inputnumber [(ngModel)]="value4" inputId="minmax" mode="decimal" [min]="0" [max]="100" [maxFractionDigits]="2" />
            </div>
        </p-fluid>
    `,
    standalone: true,
    imports: [InputNumberModule, FormsModule]
})
export class InputnumberNumeralsDemo {
    value1: number = 42723;
    value2: number = 58151;
    value3: number = 2351.35;
    value4: number = 50;
}
```

## Locale

Localization information such as grouping and decimal symbols are defined with the locale property which defaults to the user locale.

```typescript
import { Component } from '@angular/core';
import { FormsModule } from '@angular/forms';
import { InputNumberModule } from '@openng/optimus-ui/inputnumber';

@Component({
    template: `
        <p-fluid class="card flex flex-wrap gap-4">
            <div class="flex-auto">
                <label class="block font-bold mb-2" for="locale-user">User Locale</label>
                <p-inputnumber [(ngModel)]="value1" inputId="locale-user" [minFractionDigits]="2" />
            </div>
            <div class="flex-auto">
                <label class="block font-bold mb-2" for="locale-us">United States Locale</label>
                <p-inputnumber [(ngModel)]="value2" inputId="locale-us" mode="decimal" locale="en-US" [minFractionDigits]="2" />
            </div>
            <div class="flex-auto">
                <label class="block font-bold mb-2" for="locale-german">German Locale</label>
                <p-inputnumber [(ngModel)]="value3" inputId="locale-german" mode="decimal" locale="de-DE" [minFractionDigits]="2" />
            </div>
            <div class="flex-auto">
                <label class="block font-bold mb-2" for="locale-indian">Indian Locale</label>
                <p-inputnumber [(ngModel)]="value4" inputId="locale-indian" mode="decimal" locale="en-IN" [minFractionDigits]="2" />
            </div>
        </p-fluid>
    `,
    standalone: true,
    imports: [InputNumberModule, FormsModule]
})
export class InputnumberLocaleDemo {
    value1: number = 151351;
    value2: number = 115744;
    value3: number = 635524;
    value4: number = 732762;
}
```

## Currency

Currency formatting is specified by setting the mode option to currency and currency property. In addition currencyDisplay option allows how the currency is displayed, valid values are "symbol" (default) or "code".

```typescript
import { Component } from '@angular/core';
import { FormsModule } from '@angular/forms';
import { InputNumberModule } from '@openng/optimus-ui/inputnumber';

@Component({
    template: `
        <p-fluid class="card flex flex-wrap gap-4">
            <div class="flex-auto">
                <label class="block font-bold mb-2" for="currency-us">United States</label>
                <p-inputnumber [(ngModel)]="value1" inputId="currency-us" mode="currency" currency="USD" locale="en-US" />
            </div>
            <div class="flex-auto">
                <label class="block font-bold mb-2" for="currency-germany">Germany</label>
                <p-inputnumber [(ngModel)]="value2" mode="currency" inputId="currency-germany" currency="EUR" locale="de-DE" />
            </div>
            <div class="flex-auto">
                <label class="block font-bold mb-2" for="currency-india">India</label>
                <p-inputnumber [(ngModel)]="value3" mode="currency" inputId="currency-india" currency="INR" currencyDisplay="code" locale="en-IN" />
            </div>
            <div class="flex-auto">
                <label class="block font-bold mb-2" for="currency-japan">Japan</label>
                <p-inputnumber [(ngModel)]="value4" mode="currency" inputId="currency-japan" currency="JPY" locale="jp-JP" />
            </div>
        </p-fluid>
    `,
    standalone: true,
    imports: [InputNumberModule, FormsModule]
})
export class InputnumberCurrencyDemo {
    value1: number = 1500;
    value2: number = 2500;
    value3: number = 4250;
    value4: number = 5002;
}
```

## Prefix & Suffix

Custom texts e.g. units can be placed before or after the input section with the prefix and suffix properties.

```typescript
import { Component } from '@angular/core';
import { FormsModule } from '@angular/forms';
import { InputNumberModule } from '@openng/optimus-ui/inputnumber';

@Component({
    template: `
        <p-fluid class="card flex flex-wrap gap-4">
            <div class="flex-auto">
                <label class="font-bold block mb-2" for="mile">Mile</label>
                <p-inputnumber [(ngModel)]="value1" inputId="mile" suffix=" mi" />
            </div>
            <div class="flex-auto">
                <label class="font-bold block mb-2" for="percent">Percent</label>
                <p-inputnumber [(ngModel)]="value2" inputId="percent" prefix="%" />
            </div>
            <div class="flex-auto">
                <label class="font-bold block mb-2" for="expiry">Expiry</label>
                <p-inputnumber [(ngModel)]="value3" inputId="expiry" prefix="Expires in " suffix=" days" />
            </div>
            <div class="flex-auto">
                <label class="font-bold block mb-2" for="temperature">Temperature</label>
                <p-inputnumber [(ngModel)]="value4" prefix="↑ " inputId="temperature" suffix="℃" [min]="0" [max]="40" />
            </div>
        </p-fluid>
    `,
    standalone: true,
    imports: [InputNumberModule, FormsModule]
})
export class InputnumberPrefixsuffixDemo {
    value1: number = 20;
    value2: number = 50;
    value3: number = 10;
    value4: number = 20;
}
```

## Buttons

Spinner buttons are enabled using the showButtons options and layout is defined with the buttonLayout . Default value is "stacked" whereas "horizontal" and "stacked" are alternatives. Note that even there are no buttons, up and down arrow keys can be used to spin the values with keyboard.

```typescript
import { Component } from '@angular/core';
import { FormsModule } from '@angular/forms';
import { InputNumberModule } from '@openng/optimus-ui/inputnumber';

@Component({
    template: `
        <p-fluid class="card flex flex-wrap gap-4">
            <div class="flex-auto">
                <label class="mb-2 block font-bold" for="stacked">Stacked</label>
                <p-inputnumber [(ngModel)]="value1" [showButtons]="true" inputId="stacked" mode="currency" currency="USD" />
            </div>
            <div class="flex-auto">
                <label class="mb-2 block font-bold" for="minmax-buttons">Min-Max Boundaries</label>
                <p-inputnumber [(ngModel)]="value2" mode="decimal" [showButtons]="true" inputId="minmax-buttons" [min]="0" [max]="100" [maxFractionDigits]="2" />
            </div>
            <div class="flex-auto">
                <label class="mb-2 block font-bold" for="horizontal">Horizontal with Step</label>
                <p-inputnumber [(ngModel)]="value3" [showButtons]="true" buttonLayout="horizontal" inputId="horizontal" spinnerMode="horizontal" [step]="0.25" mode="currency" currency="EUR">
                    <ng-template #incrementbuttonicon>
                        <span class="pi pi-plus"></span>
                    </ng-template>
                    <ng-template #decrementbuttonicon>
                        <span class="pi pi-minus"></span>
                    </ng-template>
                </p-inputnumber>
            </div>
        </p-fluid>
    `,
    standalone: true,
    imports: [InputNumberModule, FormsModule]
})
export class InputnumberButtonsDemo {
    value1: number = 20;
    value2: number = 10.5;
    value3: number = 25;
}
```

## Vertical

Buttons can also placed vertically by setting buttonLayout as vertical .

```typescript
import { Component } from '@angular/core';
import { FormsModule } from '@angular/forms';
import { InputNumberModule } from '@openng/optimus-ui/inputnumber';

@Component({
    template: `
        <div class="card flex justify-center">
            <p-inputnumber [(ngModel)]="value1" [showButtons]="true" buttonLayout="vertical" spinnerMode="vertical" inputId="vertical" [inputStyle]="{ width: '3rem' }">
                <ng-template #incrementbuttonicon>
                    <span class="pi pi-plus"></span>
                </ng-template>
                <ng-template #decrementbuttonicon>
                    <span class="pi pi-minus"></span>
                </ng-template>
            </p-inputnumber>
        </div>
    `,
    standalone: true,
    imports: [InputNumberModule, FormsModule]
})
export class InputnumberVerticalDemo {
    value1: number = 50;
}
```

## Float Label

A floating label appears on top of the input field when focused. Visit FloatLabel documentation for more information.

```typescript
import { Component } from '@angular/core';
import { FormsModule } from '@angular/forms';
import { FloatLabelModule } from '@openng/optimus-ui/floatlabel';
import { InputNumberModule } from '@openng/optimus-ui/inputnumber';

@Component({
    template: `
        <div class="card flex flex-wrap justify-center items-end gap-4">
            <p-floatlabel>
                <p-inputnumber [(ngModel)]="value1" inputId="over_label" mode="currency" currency="USD" locale="en-US" />
                <label for="over_label">Over Label</label>
            </p-floatlabel>
            <p-floatlabel variant="in">
                <p-inputnumber [(ngModel)]="value2" inputId="in_label" mode="currency" currency="USD" locale="en-US" />
                <label for="in_label">In Label</label>
            </p-floatlabel>
            <p-floatlabel variant="on">
                <p-inputnumber [(ngModel)]="value3" inputId="on_label" mode="currency" currency="USD" locale="en-US" />
                <label for="on_label">On Label</label>
            </p-floatlabel>
        </div>
    `,
    standalone: true,
    imports: [FloatLabelModule, InputNumberModule, FormsModule]
})
export class InputnumberFloatlabelDemo {
    value1: number | undefined;
    value2: number | undefined;
    value3: number | undefined;
}
```

## Ifta Label

IftaLabel is used to create infield top aligned labels. Visit IftaLabel documentation for more information.

```typescript
import { Component } from '@angular/core';
import { FormsModule } from '@angular/forms';
import { IftaLabelModule } from '@openng/optimus-ui/iftalabel';
import { InputNumberModule } from '@openng/optimus-ui/inputnumber';

@Component({
    template: `
        <div class="card flex justify-center">
            <p-iftalabel>
                <p-inputnumber [(ngModel)]="value" inputId="price_input" mode="currency" currency="USD" locale="en-US" />
                <label for="price_input">Price</label>
            </p-iftalabel>
        </div>
    `,
    standalone: true,
    imports: [IftaLabelModule, InputNumberModule, FormsModule]
})
export class InputnumberIftalabelDemo {
    value: number | undefined;
}
```

## Clear Icon

When showClear is enabled, a clear icon is displayed to clear the value.

```typescript
import { Component } from '@angular/core';
import { FormsModule } from '@angular/forms';
import { InputNumberModule } from '@openng/optimus-ui/inputnumber';

@Component({
    template: `
        <div class="card flex justify-center">
            <p-inputnumber [(ngModel)]="value" inputId="price_input" mode="currency" currency="USD" locale="en-US" [showClear]="true" inputStyleClass="w-56" />
        </div>
    `,
    standalone: true,
    imports: [InputNumberModule, FormsModule]
})
export class InputnumberCleariconDemo {
    value: number | undefined;
}
```

## Sizes

InputNumber provides small and large sizes as alternatives to the base.

```typescript
import { Component } from '@angular/core';
import { FormsModule } from '@angular/forms';
import { InputNumberModule } from '@openng/optimus-ui/inputnumber';

@Component({
    template: `
        <div class="card flex flex-col items-center gap-4">
            <p-inputnumber [(ngModel)]="value1" size="small" placeholder="Small" mode="currency" currency="USD" locale="en-US" />
            <p-inputnumber [(ngModel)]="value2" placeholder="Normal" mode="currency" currency="USD" locale="en-US" />
            <p-inputnumber [(ngModel)]="value3" size="large" placeholder="Large" mode="currency" currency="USD" locale="en-US" />
        </div>
    `,
    standalone: true,
    imports: [InputNumberModule, FormsModule]
})
export class InputnumberSizesDemo {
    value1!: number;
    value2!: number;
    value3!: number;
}
```

## Fluid

The fluid prop makes the component take up the full width of its container when set to true.

```typescript
import { Component } from '@angular/core';
import { FormsModule } from '@angular/forms';
import { InputNumberModule } from '@openng/optimus-ui/inputnumber';

@Component({
    template: `
        <div class="card">
            <p-inputnumber [(ngModel)]="value" inputId="price_input" mode="currency" currency="USD" locale="en-US" fluid />
        </div>
    `,
    standalone: true,
    imports: [InputNumberModule, FormsModule]
})
export class InputnumberFluidDemo {
    value: number | undefined;
}
```

## Filled

Specify the variant property as filled to display the component with a higher visual emphasis than the default outlined style.

```typescript
import { Component } from '@angular/core';
import { FormsModule } from '@angular/forms';
import { InputNumberModule } from '@openng/optimus-ui/inputnumber';

@Component({
    template: `
        <div class="card flex justify-center">
            <p-inputnumber variant="filled" [(ngModel)]="value1" />
        </div>
    `,
    standalone: true,
    imports: [InputNumberModule, FormsModule]
})
export class InputnumberFilledDemo {
    value1!: number;
}
```

## Disabled

When disabled is present, the element cannot be edited and focused.

```typescript
import { Component } from '@angular/core';
import { FormsModule } from '@angular/forms';
import { InputNumberModule } from '@openng/optimus-ui/inputnumber';

@Component({
    template: `
        <div class="card flex justify-center">
            <p-inputnumber inputId="integeronly" [disabled]="true" prefix="%" [(ngModel)]="value1" />
        </div>
    `,
    standalone: true,
    imports: [InputNumberModule, FormsModule]
})
export class InputnumberDisabledDemo {
    value1: number = 50;
}
```

## Invalid

The invalid state is applied using the ⁠invalid property to indicate failed validation, which can be integrated with Angular Forms.

```typescript
import { Component } from '@angular/core';
import { FormsModule } from '@angular/forms';
import { InputNumberModule } from '@openng/optimus-ui/inputnumber';

@Component({
    template: `
        <div class="card flex flex-wrap justify-center gap-4">
            <p-inputnumber [(ngModel)]="value1" [invalid]="value1 === undefined" mode="decimal" [minFractionDigits]="2" placeholder="Amount" />
            <p-inputnumber [(ngModel)]="value2" [invalid]="value2 === undefined" mode="decimal" [minFractionDigits]="2" variant="filled" placeholder="Amount" />
        </div>
    `,
    standalone: true,
    imports: [InputNumberModule, FormsModule]
})
export class InputnumberInvalidDemo {
    value1!: number;
    value2!: number;
}
```

## Accessibility

Screen Reader Value to describe the component can either be provided via label tag combined with inputId prop or using ariaLabelledBy , ariaLabel , ariaDescribedBy props. The input element uses spinbutton role in addition to the aria-valuemin , aria-valuemax and aria-valuenow attributes.

## Reactiveforms

InputNumber can also be used with reactive forms. In this case, the formControlName property is used to bind the component to a form control.

```typescript
import { Component, inject } from '@angular/core';
import { ReactiveFormsModule } from '@angular/forms';
import { InputNumberModule } from '@openng/optimus-ui/inputnumber';
import { MessageModule } from '@openng/optimus-ui/message';
import { ToastModule } from '@openng/optimus-ui/toast';
import { ButtonModule } from '@openng/optimus-ui/button';
import { MessageService } from '@openng/optimus-ui/api';

@Component({
    template: `
        <p-toast />
        <div class="card flex justify-center">
            <form [formGroup]="exampleForm" (ngSubmit)="onSubmit()" class="flex flex-col gap-4">
                <div class="flex flex-col gap-1">
                    <p-inputnumber inputId="integeronly" formControlName="value" [invalid]="isInvalid('value')" />
                    @if (isInvalid('value')) {
                        <p-message severity="error" size="small" variant="simple">Number is required.</p-message>
                    }
                </div>
                <button pButton severity="secondary" type="submit"><span pButtonLabel>Submit</span></button>
            </form>
        </div>
    `,
    standalone: true,
    imports: [InputNumberModule, MessageModule, ToastModule, ButtonModule, ReactiveFormsModule]
})
export class InputnumberReactiveformsDemo {
    messageService = inject(MessageService);
    exampleForm: FormGroup | undefined;
    formSubmitted: boolean = false;

    constructor() {
        this.exampleForm = this.fb.group({
                    value: [undefined, Validators.required]
                });
    }

    onSubmit() {
        this.formSubmitted = true;
        if (this.exampleForm.valid) {
            this.messageService.add({ severity: 'success', summary: 'Success', detail: 'Form Submitted', life: 3000 });
            this.exampleForm.reset();
            this.formSubmitted = false;
        }
    }

    isInvalid(controlName: string) {
        const control = this.exampleForm.get(controlName);
        return control?.invalid && (control.touched || this.formSubmitted);
    }
}
```

## Templatedrivenforms

```typescript
import { Component, inject } from '@angular/core';
import { FormsModule } from '@angular/forms';
import { InputNumberModule } from '@openng/optimus-ui/inputnumber';
import { MessageModule } from '@openng/optimus-ui/message';
import { ToastModule } from '@openng/optimus-ui/toast';
import { ButtonModule } from '@openng/optimus-ui/button';
import { MessageService } from '@openng/optimus-ui/api';

@Component({
    template: `
        <p-toast />
        <div class="card flex justify-center">
            <form #exampleForm="ngForm" (ngSubmit)="onSubmit(exampleForm)" class="flex flex-col gap-4">
                <div class="flex flex-col gap-1">
                    <p-inputnumber inputId="integeronly" #inputValue="ngModel" name="inputValue" [(ngModel)]="value" [invalid]="inputValue.invalid && (inputValue.touched || exampleForm.submitted)" required />
                    @if (inputValue.invalid && (inputValue.touched || exampleForm.submitted)) {
                        <p-message severity="error" size="small" variant="simple">Number is required.</p-message>
                    }
                </div>
                <button pButton severity="secondary" type="submit"><span pButtonLabel>Submit</span></button>
            </form>
        </div>
    `,
    standalone: true,
    imports: [InputNumberModule, MessageModule, ToastModule, ButtonModule, FormsModule]
})
export class InputnumberTemplatedrivenformsDemo {
    messageService = inject(MessageService);
    value: any;

    onSubmit(form: any) {
        if (form.valid) {
            this.messageService.add({ severity: 'success', summary: 'Success', detail: 'Form Submitted', life: 3000 });
            form.resetForm();
        }
    }
}
```

## API

### InputNumber

Selector: `p-inputNumber, p-inputnumber, p-input-number` · Component, standalone · works with `ngModel`, `formControl` and `formControlName`

InputNumber is an input component to provide numerical input.

#### Inputs

| Name | Type | Default | Description |
|---|---|---|---|
| `allowEmpty` | `boolean` | `true` | Determines whether the input field is empty. |
| `ariaDescribedBy` | `string \| undefined` | - | Specifies one or more IDs in the DOM that describes the input field. |
| `ariaLabel` | `string \| undefined` | - | Used to define a string that labels the input element. |
| `ariaLabelledBy` | `string \| undefined` | - | Specifies one or more IDs in the DOM that labels the input field. |
| `ariaRequired` | `boolean \| undefined` | - | Used to indicate that user input is required on an element before a form can be submitted. |
| `autocomplete` | `string \| undefined` | - | Used to define a string that autocomplete attribute the current element. |
| `autofocus` | `boolean \| undefined` | - | When present, it specifies that the component should automatically get focus on load. |
| `buttonLayout` | `string` | `'stacked'` | Layout of the buttons, valid values are "stacked" (default), "horizontal" and "vertical". |
| `currency` | `string \| undefined` | - | The currency to use in currency formatting. Possible values are the ISO 4217 currency codes, such as "USD" for the US dollar, "EUR" for the euro, or "CNY" for the Chinese RMB. There is no default value; if the style is "currency", the currency property must be provided. |
| `currencyDisplay` | `any` | - | How to display the currency in currency formatting. Possible values are "symbol" to use a localized currency symbol such as €, ü"code" to use the ISO currency code, "name" to use a localized currency name such as "dollar"; the default is "symbol". |
| `decrementButtonClass` | `string \| undefined` | - | Style class of the decrement button. |
| `decrementButtonIcon` | `string \| undefined` | - | Style class of the decrement button. |
| `disabled` | `boolean \| undefined` | - | When present, it specifies that the component should have disabled state style. |
| `dt` | `Object \| undefined` | - | Defines scoped design tokens of the component. |
| `fluid` | `boolean \| undefined` | - | Spans 100% width of the container when enabled. |
| `format` | `boolean` | `true` | Whether to format the value. |
| `incrementButtonClass` | `string \| undefined` | - | Style class of the increment button. |
| `incrementButtonIcon` | `string \| undefined` | - | Style class of the increment button. |
| `inputId` | `string \| undefined` | - | Identifier of the focus input to match a label defined for the component. |
| `inputSize` | `number \| null \| undefined` | - | Specifies the visible width of the input element in characters. |
| `inputStyle` | `any` | - | Inline style of the input field. |
| `inputStyleClass` | `string \| undefined` | - | Style class of the input field. |
| `invalid` | `boolean \| undefined` | - | When present, it specifies that the component should have invalid state style. |
| `locale` | `string \| undefined` | - | Locale to be used in formatting. |
| `localeMatcher` | `any` | - | The locale matching algorithm to use. Possible values are "lookup" and "best fit"; the default is "best fit". See Locale Negotiation for details. |
| `max` | `number \| null \| undefined` | - | The value must be less than or equal to the value. |
| `maxFractionDigits` | `number \| undefined` | - | The maximum number of fraction digits to use. Possible values are from 0 to 20; the default for plain number formatting is the larger of minimumFractionDigits and 3; the default for currency formatting is the larger of minimumFractionDigits and the number of minor unit digits provided by the ISO 4217 currency code list (2 if the list doesn't provide that information). The decimal separator key is only accepted when this is set to a value greater than 0; without it, typing is limited to integers. |
| `maxlength` | `number \| null \| undefined` | - | The number of characters (code points) must not exceed the value of the attribute. |
| `min` | `number \| null \| undefined` | - | The value must be greater than or equal to the value. |
| `minFractionDigits` | `number \| undefined` | - | The minimum number of fraction digits to use. Possible values are from 0 to 20; the default for plain number and percent formatting is 0; the default for currency formatting is the number of minor unit digits provided by the ISO 4217 currency code list (2 if the list doesn't provide that information). |
| `minlength` | `number \| null \| undefined` | - | The number of characters (code points) must not be less than the value of the attribute, if non-empty. |
| `mode` | `any` | `'decimal'` | Defines the behavior of the component, valid values are "decimal" and "currency". |
| `name` | `string \| undefined` | - | When present, it specifies that the name of the input. |
| `pattern` | `string \| null \| undefined` | - | Specifies the value must match the pattern. |
| `placeholder` | `string \| undefined` | - | Advisory information to display on input. |
| `prefix` | `string \| undefined` | - | Text to display before the value. |
| `pt` | `InputNumberPassThrough` | - | Used to pass attributes to DOM elements inside the component. |
| `ptOptions` | `PassThroughOptions \| undefined` | - | Used to configure passthrough(pt) options of the component. |
| `readonly` | `boolean \| undefined` | - | When present, it specifies that an input field is read-only. |
| `required` | `boolean \| undefined` | - | There must be a value (if set). |
| `showButtons` | `boolean` | `false` | Displays spinner buttons. |
| `showClear` | `boolean` | `false` | When enabled, a clear icon is displayed to clear the value. |
| `size` | `"large" \| "small"` | - | Specifies the size of the component. |
| `step` | `number \| null \| undefined` | - | Unless the step is set to the any literal, the value must be min + an integral multiple of the step. |
| `styleClass` | `string \| undefined` | - | Style class of the component. **Deprecated**: since v20.0.0, use `class` instead. |
| `suffix` | `string \| undefined` | - | Text to display after the value. |
| `tabindex` | `number \| undefined` | - | Specifies tab order of the element. |
| `title` | `string \| undefined` | - | Title text of the input text. |
| `unstyled` | `boolean \| undefined` | - | Indicates whether the component should be rendered without styles. |
| `useGrouping` | `boolean` | `true` | Whether to use grouping separators, such as thousands separators or thousand/lakh/crore separators. |
| `variant` | `"filled" \| "outlined"` | `'outlined'` | Specifies the input variant of the component. |

#### Outputs

| Name | Payload | Description |
|---|---|---|
| `onBlur` | `Event` | Callback to invoke when the component loses focus. |
| `onClear` | `void` | Callback to invoke when clear token is clicked. |
| `onFocus` | `Event` | Callback to invoke when the component receives focus. |
| `onInput` | `InputNumberInputEvent` | Callback to invoke on input. |
| `onKeyDown` | `KeyboardEvent` | Callback to invoke on input key press. |

#### Templates

Define with `<ng-template #name let-context>` inside the `p-inputNumber` element.

| Name | Context | Description |
|---|---|---|
| `clearicon` | - | Custom clear icon template. |
| `incrementbuttonicon` | - | Custom increment button icon template. |
| `decrementbuttonicon` | - | Custom decrement button icon template. |

## Pass Through Options

| Name | Type | Description |
|---|---|---|
| `host` | `PassThroughOption<HTMLElement, I>` | Used to pass attributes to the host's DOM element. |
| `root` | `PassThroughOption<HTMLElement, I>` | Used to pass attributes to the root's DOM element. |
| `pcInputText` | `InputTextPassThrough` | Used to pass attributes to the InputText component. |
| `clearIcon` | `PassThroughOption<HTMLSpanElement, I>` | Used to pass attributes to the clear icon's DOM element. |
| `buttonGroup` | `PassThroughOption<HTMLSpanElement, I>` | Used to pass attributes to the button group's DOM element. |
| `incrementButton` | `PassThroughOption<HTMLButtonElement, I>` | Used to pass attributes to the increment button's DOM element. |
| `decrementButton` | `PassThroughOption<HTMLButtonElement, I>` | Used to pass attributes to the decrement button's DOM element. |
| `incrementButtonIcon` | `PassThroughOption<HTMLSpanElement, I>` | Used to pass attributes to the increment button icon's DOM element. |
| `decrementButtonIcon` | `PassThroughOption<HTMLSpanElement, I>` | Used to pass attributes to the decrement button icon's DOM element. |

## Theming

### CSS Classes

| Class | Description |
|---|---|
| `p-inputnumber` | Class name of the root element |
| `p-inputnumber-input` | Class name of the input element |
| `p-inputnumber-button-group` | Class name of the button group element |
| `p-inputnumber-increment-button` | Class name of the increment button element |
| `p-inputnumber-decrement-button` | Class name of the decrement button element |
| `p-autocomplete-clear-icon` | Class name of the clear icon |

### Design Tokens

| Token | CSS Variable | Description |
|---|---|---|
| `inputnumber.transition.duration` | `--p-inputnumber-transition-duration` | Transition duration of root |
| `inputnumber.button.width` | `--p-inputnumber-button-width` | Width of button |
| `inputnumber.button.border.radius` | `--p-inputnumber-button-border-radius` | Border radius of button |
| `inputnumber.button.vertical.padding` | `--p-inputnumber-button-vertical-padding` | Vertical padding of button |
| `inputnumber.button.background` | `--p-inputnumber-button-background` | Background of button |
| `inputnumber.button.hover.background` | `--p-inputnumber-button-hover-background` | Hover background of button |
| `inputnumber.button.active.background` | `--p-inputnumber-button-active-background` | Active background of button |
| `inputnumber.button.border.color` | `--p-inputnumber-button-border-color` | Border color of button |
| `inputnumber.button.hover.border.color` | `--p-inputnumber-button-hover-border-color` | Hover border color of button |
| `inputnumber.button.active.border.color` | `--p-inputnumber-button-active-border-color` | Active border color of button |
| `inputnumber.button.color` | `--p-inputnumber-button-color` | Color of button |
| `inputnumber.button.hover.color` | `--p-inputnumber-button-hover-color` | Hover color of button |
| `inputnumber.button.active.color` | `--p-inputnumber-button-active-color` | Active color of button |
