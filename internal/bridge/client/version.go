package client

const ProductVersionScript = `format ["%1 %2.%3.%4 %5", productVersion select 0, productVersion select 2, productVersion select 3, productVersion select 4, productVersion select 6]`
